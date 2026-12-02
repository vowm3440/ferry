package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"ferry/internal/netmon"
	"ferry/internal/spec"
)

const (
	tunHealDefaultDebounce = 2500 * time.Millisecond
	tunHealDefaultCooldown = 15 * time.Second
	tunHealFailureWindow   = 5 * time.Minute
	tunHealMaxFailures     = 3
)

type tunHealer struct {
	mu          sync.Mutex
	debounce    time.Duration
	cooldown    time.Duration
	lastHealAt  time.Time
	failures    []time.Time
	pausedUntil time.Time
	healCount   int
	now         func() time.Time
	tunHealthy  func() bool
}

func newTunHealer() *tunHealer {
	return &tunHealer{
		debounce:   tunHealDefaultDebounce,
		cooldown:   tunHealDefaultCooldown,
		now:        time.Now,
		tunHealthy: netmon.HasActiveTunAdapter,
	}
}

func (s *Session) isTunAdapterHealthy() bool {
	h := s.ensureTunHealer()
	h.mu.Lock()
	fn := h.tunHealthy
	h.mu.Unlock()
	if fn == nil {
		return netmon.HasActiveTunAdapter()
	}
	return fn()
}

func (s *Session) ensureTunHealer() *tunHealer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tunHealer == nil {
		s.tunHealer = newTunHealer()
	}
	return s.tunHealer
}

// HealTunOnNetworkEvent triggers controlled TUN recovery when TUN is running
// and the host wakes from sleep or experiences a network/route change.
func (s *Session) HealTunOnNetworkEvent(ctx context.Context, reason string) error {
	h := s.ensureTunHealer()
	now := h.now()
	if !h.allowAttempt(now) {
		return nil
	}
	start := time.Now()
	s.mu.Lock()
	if !s.config.Inbound.Tun.Enabled {
		s.mu.Unlock()
		return nil
	}
	state := s.state(ctx)
	if state.Status != "running" && !s.recovery.desired {
		s.mu.Unlock()
		return nil
	}
	err := s.restartTunCoreLocked(ctx)
	s.mu.Unlock()
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		paused, count := h.recordFailure(now)
		s.AppendAppLog("warn", fmt.Sprintf("[TUN 自愈] 触发原因=%s，恢复失败（连续 %d 次），耗时=%dms", reason, count, elapsed))
		if paused {
			s.AppendAppLog("error", "[TUN 自愈] 连续恢复失败达到上限，已冷却暂停 5 分钟以避免重启风暴")
		}
		return err
	}
	h.recordSuccess(now)
	s.AppendAppLog("info", fmt.Sprintf("[TUN 自愈] 触发原因=%s，恢复成功，耗时=%dms", reason, elapsed))
	return nil
}

func (s *Session) restartTunCoreLocked(ctx context.Context) error {
	if err := s.remote.Stop(ctx); err != nil {
		return err
	}
	if err := s.startConfig(ctx, s.config); err != nil {
		return err
	}
	return s.restoreSelections(ctx, s.config, s.selected)
}

func (h *tunHealer) allowAttempt(now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if now.Before(h.pausedUntil) {
		return false
	}
	if !h.lastHealAt.IsZero() && now.Sub(h.lastHealAt) < h.cooldown {
		return false
	}
	return true
}

func (s *Session) isCoreResponsive(ctx context.Context) bool {
	s.mu.Lock()
	tunOn := s.config.Inbound.Tun.Enabled
	desired := s.recovery.desired
	remote := s.remote
	s.mu.Unlock()
	if !tunOn || remote == nil {
		return true
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	st, err := remote.Status(probeCtx)
	if err != nil {
		return false
	}
	if st.Status != "running" {
		return !desired
	}
	return true
}

func (s *Session) TunHealCount() int {
	h := s.ensureTunHealer()
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.healCount
}

func (h *tunHealer) recordSuccess(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lastHealAt = now
	h.healCount++
	h.failures = nil
	h.pausedUntil = time.Time{}
}

func (h *tunHealer) recordFailure(now time.Time) (bool, int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lastHealAt = now
	kept := h.failures[:0]
	for _, ts := range h.failures {
		if now.Sub(ts) < tunHealFailureWindow {
			kept = append(kept, ts)
		}
	}
	h.failures = append(kept, now)
	if len(h.failures) >= tunHealMaxFailures {
		h.pausedUntil = now.Add(tunHealFailureWindow)
		return true, len(h.failures)
	}
	return false, len(h.failures)
}

// DetectVirtualAdapters returns active local virtual adapter CIDRs for TUN exclusion.
func (s *System) DetectVirtualAdapters(context.Context) ([]netmon.VirtualAdapter, error) {
	return netmon.DetectVirtualAdapters()
}

// TunExcludePresets returns built-in categorized TUN route exclude presets.
func (s *System) TunExcludePresets(context.Context) ([]netmon.ExcludePreset, error) {
	return netmon.ExcludePresets(), nil
}

// PhysicalInterfaces returns active non-virtual physical network interfaces
// (excluding FerryTun and detected VPN/VM virtual adapters) for explicit binding.
func (s *System) PhysicalInterfaces(context.Context) ([]netmon.LANInterface, error) {
	raw, err := netmon.ListPhysicalLANInterfaces()
	if err != nil {
		return []netmon.LANInterface{}, err
	}
	out := make([]netmon.LANInterface, 0, len(raw))
	seen := map[string]bool{}
	for _, it := range raw {
		if it.Name == "" || seen[it.Name] {
			continue
		}
		seen[it.Name] = true
		out = append(out, it)
	}
	return out, nil
}

// DefaultFakeIPFilter returns curated domains that bypass FakeIP under Windows Dnscache.
func (s *System) DefaultFakeIPFilter(context.Context) []string {
	return spec.DefaultFakeIPFilter()
}
