package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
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

var errTunRecoveryInProgress = errors.New("网络恢复正在进行，请稍后重试")

type tunHealer struct {
	mu            sync.Mutex
	debounce      time.Duration
	cooldown      time.Duration
	lastHealAt    time.Time
	failures      []time.Time
	pausedUntil   time.Time
	healCount     int
	pending       bool
	pendingReason string
	now           func() time.Time
	tunHealthy    func() bool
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
		if reason == netmon.ReasonPowerResume || h.healPending() {
			h.queueHeal(reason)
		}
		return nil
	}
	start := time.Now()
	remote, ctrl, config, selected, err := s.beginTunHealing(ctx, h, reason)
	if err != nil || remote == nil {
		return err
	}
	defer s.finishTunHealing()
	err = restartTunCore(ctx, remote, ctrl, config, selected)
	return s.recordTunHealResult(h, now, start, reason, err)
}

func (s *Session) beginTunHealing(ctx context.Context, h *tunHealer, reason string) (Remote, ServiceController, spec.RunSpec, map[string]string, error) {
	s.mu.Lock()
	if !s.config.Inbound.Tun.Enabled {
		s.mu.Unlock()
		h.clearPending()
		return nil, nil, spec.RunSpec{}, nil, nil
	}
	if s.tunHealing {
		s.mu.Unlock()
		h.queueHeal(reason)
		return nil, nil, spec.RunSpec{}, nil, nil
	}
	remote, desired := s.remote, s.recovery.desired
	s.mu.Unlock()
	state, statusErr := remote.Status(ctx)
	if statusErr != nil {
		state.Status = "error"
	}
	if state.Status != "running" && !desired {
		h.clearPending()
		return nil, nil, spec.RunSpec{}, nil, nil
	}
	s.mu.Lock()
	if !s.config.Inbound.Tun.Enabled {
		s.mu.Unlock()
		h.clearPending()
		return nil, nil, spec.RunSpec{}, nil, nil
	}
	if s.tunHealing {
		s.mu.Unlock()
		h.queueHeal(reason)
		return nil, nil, spec.RunSpec{}, nil, nil
	}
	if s.remote != remote {
		s.mu.Unlock()
		h.queueHeal(reason)
		return nil, nil, spec.RunSpec{}, nil, nil
	}
	s.tunHealing = true
	ctrl, config := s.serviceCtrl, s.config.Clone()
	selected := maps.Clone(s.selected)
	s.mu.Unlock()
	h.clearPending()
	return remote, ctrl, config, selected, nil
}

func (s *Session) recordTunHealResult(h *tunHealer, now, start time.Time, reason string, err error) error {
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		cleanupErr := s.disableOwnedProxyAfterTunFailure()
		paused, count := h.recordFailure(now)
		s.AppendAppLog("warn", fmt.Sprintf("[TUN 自愈] 触发原因=%s，恢复失败（连续 %d 次），耗时=%dms", reason, count, elapsed))
		if paused {
			s.AppendAppLog("error", "[TUN 自愈] 连续恢复失败达到上限，已冷却暂停 5 分钟以避免重启风暴")
		}
		return errors.Join(err, cleanupErr)
	}
	h.recordSuccess(now)
	s.AppendAppLog("info", fmt.Sprintf("[TUN 自愈] 触发原因=%s，恢复成功，耗时=%dms", reason, elapsed))
	return nil
}

func (s *Session) disableOwnedProxyAfterTunFailure() error {
	s.mu.Lock()
	proxy, wanted := s.proxy, s.recovery.proxyWanted
	s.mu.Unlock()
	if proxy == nil || !wanted {
		return nil
	}
	if err := proxy.Disable(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.proxy == proxy {
		s.recovery.proxyWanted = false
	}
	s.mu.Unlock()
	return nil
}

func (s *Session) refreshOwnedProxyAfterWake() error {
	s.mu.Lock()
	proxy, wanted := s.proxy, s.recovery.proxyWanted
	port := int(s.config.Inbound.MixedPort)
	s.mu.Unlock()
	if proxy == nil || !wanted {
		return nil
	}
	if err := proxy.Enable(port); err != nil {
		return err
	}
	s.mu.Lock()
	stillOwned := s.proxy == proxy && s.recovery.proxyWanted
	s.mu.Unlock()
	if !stillOwned {
		return proxy.Disable()
	}
	return nil
}

func (h *tunHealer) queueHeal(reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pending = true
	if h.pendingReason != netmon.ReasonPowerResume {
		h.pendingReason = reason
	}
}

func (h *tunHealer) healPending() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pending
}

func (h *tunHealer) pendingHealReason(fallback string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pendingReason != "" {
		return h.pendingReason
	}
	return fallback
}

func (h *tunHealer) clearPending() {
	h.mu.Lock()
	h.pending, h.pendingReason = false, ""
	h.mu.Unlock()
}

func (h *tunHealer) pendingRetryDelay(now time.Time) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.pending {
		return 0
	}
	if now.Before(h.pausedUntil) {
		return h.pausedUntil.Sub(now)
	}
	if !h.lastHealAt.IsZero() && now.Sub(h.lastHealAt) < h.cooldown {
		return h.cooldown - now.Sub(h.lastHealAt)
	}
	return 0
}

func (s *Session) finishTunHealing() {
	s.mu.Lock()
	s.tunHealing = false
	s.mu.Unlock()
}

func restartTunCore(ctx context.Context, remote Remote, ctrl ServiceController, config spec.RunSpec, selected map[string]string) error {
	if err := ensureTunService(ctrl, config.Inbound.Tun.Enabled); err != nil {
		return err
	}
	if err := remote.Stop(ctx); err != nil {
		return err
	}
	if err := sendStartupConfig(ctx, startupConfig(config), remote.Start); err != nil {
		return err
	}
	if err := restoreSelectionsOn(ctx, remote, config, selected); err != nil {
		return errors.Join(err, stopStartedTunCore(remote))
	}
	return nil
}

func stopStartedTunCore(remote Remote) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stop := remote.Stop
	if owner, ok := remote.(interface{ StopStarted(context.Context) error }); ok {
		stop = owner.StopStarted
	}
	return stop(ctx)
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
