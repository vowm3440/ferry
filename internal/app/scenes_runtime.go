package app

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"ferry/internal/netmon"
	"ferry/internal/spec"
)

const sceneDefaultDebounce = 3 * time.Second

type SceneStatus struct {
	sequence        uint64
	AutoEnabled     bool                      `json:"autoEnabled"`
	Paused          bool                      `json:"paused"`
	ManualOverride  bool                      `json:"manualOverride"`
	ActiveSceneID   string                    `json:"activeSceneId,omitempty"`
	ActiveSceneName string                    `json:"activeSceneName,omitempty"`
	Network         netmon.NetworkFingerprint `json:"network"`
}

type sceneRuntime struct {
	paused              bool
	manualOverrideHash  string
	lastAppliedHash     string
	lastAppliedRevision uint64
	retry               bool
	request             uint64
	sample              uint64
	statusSequence      uint64
	emitting            bool
	pending             *SceneStatus
	activeSceneID       string
	activeSceneName     string
	lastFingerprint     netmon.NetworkFingerprint
	fingerprintFn       func() netmon.NetworkFingerprint
}

type Scenes struct{ session *Session }

func (s *Session) Scenes() *Scenes { return &Scenes{session: s} }

func (s *Session) ensureSceneRuntimeLocked() *sceneRuntime {
	if s.sceneRT == nil {
		s.sceneRT = &sceneRuntime{
			lastFingerprint: netmon.NetworkFingerprint{Subnets: []string{}, Gateways: []string{}},
			fingerprintFn:   netmon.CurrentFingerprint,
		}
	}
	return s.sceneRT
}

func (s *Session) markSceneManualOverrideLocked() (SceneStatus, bool) {
	rt := s.ensureSceneRuntimeLocked()
	rt.request++
	rt.retry = true
	if rt.lastFingerprint.Hash != "" {
		rt.manualOverrideHash = rt.lastFingerprint.Hash
		return s.changedSceneStatusLocked(), true
	}
	return SceneStatus{}, false
}

func (s *Session) emitSceneStatus(status SceneStatus, ok bool) {
	if !ok {
		return
	}
	s.mu.Lock()
	rt := s.ensureSceneRuntimeLocked()
	if status.sequence != rt.statusSequence {
		s.mu.Unlock()
		return
	}
	if rt.emitting {
		rt.pending = &status
		s.mu.Unlock()
		return
	}
	rt.emitting = true
	for {
		s.mu.Unlock()
		s.emit("scene:status", status)
		s.mu.Lock()
		if rt.pending == nil {
			rt.emitting = false
			s.mu.Unlock()
			return
		}
		status, rt.pending = *rt.pending, nil
	}
}

func (s *Session) changedSceneStatusLocked() SceneStatus {
	s.ensureSceneRuntimeLocked().statusSequence++
	return s.buildSceneStatusLocked()
}

func (s *Session) buildSceneStatusLocked() SceneStatus {
	rt := s.ensureSceneRuntimeLocked()
	fp := rt.lastFingerprint
	fp.Subnets, fp.Gateways = nonNilStrings(fp.Subnets), nonNilStrings(fp.Gateways)
	return SceneStatus{
		sequence:        rt.statusSequence,
		AutoEnabled:     s.settings.AutoSceneEnabled,
		Paused:          rt.paused,
		ManualOverride:  rt.manualOverrideHash != "" && rt.manualOverrideHash == fp.Hash,
		ActiveSceneID:   rt.activeSceneID,
		ActiveSceneName: rt.activeSceneName,
		Network:         fp,
	}
}

func (sc *Scenes) Status(context.Context) (SceneStatus, error) {
	sc.session.mu.Lock()
	defer sc.session.mu.Unlock()
	return sc.session.buildSceneStatusLocked(), nil
}

func (sc *Scenes) CurrentNetwork(context.Context) (netmon.NetworkFingerprint, error) {
	sc.session.mu.Lock()
	rt := sc.session.ensureSceneRuntimeLocked()
	rt.sample++
	fn, request, sample := rt.fingerprintFn, rt.request, rt.sample
	sc.session.mu.Unlock()
	fp := fn()
	sc.session.mu.Lock()
	if rt.request == request && rt.sample == sample && rt.lastFingerprint.Hash != fp.Hash {
		rt.request++
		rt.observe(fp)
	}
	sc.session.mu.Unlock()
	return fp, nil
}

func (sc *Scenes) SetPaused(ctx context.Context, paused bool) (SceneStatus, error) {
	sc.session.mu.Lock()
	rt := sc.session.ensureSceneRuntimeLocked()
	rt.request++
	rt.paused = paused
	status := sc.session.changedSceneStatusLocked()
	request, fn := rt.request, rt.fingerprintFn
	sc.session.mu.Unlock()
	if !paused {
		observed, _, err := sc.session.evaluateObservedScene(ctx, fn(), true, request)
		if err == nil && observed.sequence == status.sequence {
			sc.session.emitSceneStatus(observed, true)
		}
		return observed, err
	}
	sc.session.emitSceneStatus(status, true)
	return status, nil
}

func (sc *Scenes) EvaluateNow(ctx context.Context) (SceneStatus, error) {
	status, _, err := sc.session.evaluateCurrentScene(ctx, true)
	return status, err
}

// EvaluateScene matches network scenes against fp and applies actions if allowed.
func (s *Session) EvaluateScene(ctx context.Context, fp netmon.NetworkFingerprint, force bool) (SceneStatus, error) {
	status, _, err := s.evaluateSceneWithOutcome(ctx, fp, force)
	return status, err
}

func (s *Session) evaluateSceneWithOutcome(ctx context.Context, fp netmon.NetworkFingerprint, force bool) (SceneStatus, bool, error) {
	s.mu.Lock()
	rt := s.ensureSceneRuntimeLocked()
	rt.request++
	request := rt.request
	s.mu.Unlock()
	return s.evaluateObservedScene(ctx, fp, force, request)
}

func (s *Session) evaluateCurrentScene(ctx context.Context, force bool) (SceneStatus, bool, error) {
	s.mu.Lock()
	rt := s.ensureSceneRuntimeLocked()
	rt.request++
	request, fn := rt.request, rt.fingerprintFn
	s.mu.Unlock()
	return s.evaluateObservedScene(ctx, fn(), force, request)
}

func (rt *sceneRuntime) observe(fp netmon.NetworkFingerprint) {
	fp.Subnets, fp.Gateways = nonNilStrings(fp.Subnets), nonNilStrings(fp.Gateways)
	rt.lastFingerprint = fp
	if fp.Hash != rt.manualOverrideHash {
		rt.manualOverrideHash = ""
	}
}

func (s *Session) evaluateObservedScene(ctx context.Context, fp netmon.NetworkFingerprint, force bool, request uint64) (SceneStatus, bool, error) {
	s.mu.Lock()
	rt := s.ensureSceneRuntimeLocked()
	if rt.request != request {
		status := s.buildSceneStatusLocked()
		s.mu.Unlock()
		return status, false, nil
	}
	if fp.Hash == "" {
		status := s.buildSceneStatusLocked()
		s.mu.Unlock()
		return status, false, nil
	}
	rt.observe(fp)
	status, reloaded, publish, err := s.evaluateMatchedSceneLocked(ctx, fp, force)
	s.mu.Unlock()
	s.emitSceneStatus(status, publish)
	if publish && err == nil && status.ActiveSceneID != "" {
		s.AppendAppLog("info", fmt.Sprintf("[网络场景] 已应用场景「%s」", status.ActiveSceneName))
	}
	return status, reloaded, err
}

func (s *Session) evaluateMatchedSceneLocked(ctx context.Context, fp netmon.NetworkFingerprint, force bool) (SceneStatus, bool, bool, error) {
	rt := s.sceneRT
	if force && !rt.paused {
		rt.manualOverrideHash = ""
	}
	if !s.settings.AutoSceneEnabled || rt.paused || (!force && rt.manualOverrideHash != "" && rt.manualOverrideHash == fp.Hash) {
		return s.buildSceneStatusLocked(), false, false, nil
	}
	scene := MatchNetworkScene(s.settings.Scenes, fp)
	if scene == nil {
		rt.activeSceneID, rt.activeSceneName, rt.lastAppliedHash = "", "", ""
		return s.changedSceneStatusLocked(), false, true, nil
	}
	if !force && !rt.retry && fp.Hash != "" && rt.lastAppliedHash == fp.Hash && rt.activeSceneID == scene.ID && rt.lastAppliedRevision == s.revision {
		return s.buildSceneStatusLocked(), false, false, nil
	}
	if scene.ProxyMode == "tun" {
		request := rt.request
		if err := s.checkSceneTunLocked(ctx); err != nil {
			if request == rt.request {
				rt.retry = true
			}
			return s.buildSceneStatusLocked(), false, false, err
		}
	}
	reloaded, err := s.applySceneLocked(ctx, *scene)
	if err != nil {
		rt.retry = true
		return s.buildSceneStatusLocked(), false, false, err
	}
	rt.activeSceneID, rt.activeSceneName = scene.ID, scene.Name
	rt.retry = false
	rt.manualOverrideHash, rt.lastAppliedHash, rt.lastAppliedRevision = "", fp.Hash, s.revision
	return s.changedSceneStatusLocked(), reloaded, true, nil
}

func (s *Session) checkSceneTunLocked(ctx context.Context) error {
	ctrl := s.serviceCtrl
	if ctrl == nil {
		return errors.New("场景需要可用的 TUN 系统服务")
	}
	request, revision := s.sceneRT.request, s.revision
	s.mu.Unlock()
	state, err := ctrl.Status()
	s.mu.Lock()
	if request != s.sceneRT.request || revision != s.revision || ctx.Err() != nil {
		return errors.New("网络环境或设置已变更，已取消旧场景")
	}
	if err != nil || !state.Installed || !state.Running || state.NeedsRepair {
		return errors.New("场景需要可用的 TUN 系统服务")
	}
	return nil
}

var cgnatPrefix = netip.MustParsePrefix("100.64.0.0/10")

func applySceneConfigToggles(next *savedSession, sc NetworkScene) bool {
	changed := false
	if sc.EnableIntranetDNS != nil {
		target := *sc.EnableIntranetDNS
		rules := cloneDNSRules(next.Config.DNS.Rules)
		for i := range rules {
			if !isIntranetDNSRule(rules[i], next.Config.DNS.Servers) {
				continue
			}
			if rules[i].Enabled != target {
				rules[i].Enabled = target
				changed = true
			}
		}
		if changed {
			next.Config.DNS.Rules = rules
			next.Settings.DNS.Rules = cloneDNSRules(rules)
		}
	}
	if len(sc.ToggleRuleSetIDs) > 0 {
		if toggleRulesByRuleSets(&next.Config, sc.ToggleRuleSetIDs) {
			changed = true
		}
	}
	return changed
}

func isIntranetDNSRule(rule spec.DNSRule, servers []spec.DNSServer) bool {
	if rule.Server == "remote" {
		return false
	}
	if rule.Server == "direct" {
		return rule.ID == "dns-preset-intranet"
	}
	for _, srv := range servers {
		if srv.ID == rule.Server {
			return srv.IsIntranet || isPrivateDNSAddress(srv.Address)
		}
	}
	return false
}

func isPrivateDNSAddress(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	addr, err := netip.ParseAddr(u.Hostname())
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || cgnatPrefix.Contains(addr)
}

func toggleRulesByRuleSets(cfg *spec.RunSpec, tokens []string) bool {
	changed := false
	rules := slices.Clone(cfg.Rules)
	for _, raw := range tokens {
		enable := true
		id := strings.TrimSpace(raw)
		if strings.HasPrefix(id, "-") {
			enable = false
			id = strings.TrimSpace(id[1:])
		}
		if id == "" {
			continue
		}
		for i := range rules {
			if rules[i].Pinned || !ruleReferencesRuleSet(rules[i], id) {
				continue
			}
			if rules[i].Enabled != enable {
				rules[i].Enabled = enable
				changed = true
			}
		}
	}
	if changed {
		cfg.Rules = rules
	}
	return changed
}

func ruleReferencesRuleSet(r spec.Rule, id string) bool {
	wantCustom := spec.CustomRuleSetPrefix + id
	for _, h := range r.Hosts {
		if h == id || h == wantCustom || strings.ReplaceAll(h, ":", "-") == id {
			return true
		}
	}
	return false
}

func findSelectGroupInSpec(cfg spec.RunSpec, target string) (string, bool) {
	if len(cfg.Groups) == 0 {
		for _, n := range cfg.Nodes {
			if n.ID == target {
				return "proxy", true
			}
		}
		return "", false
	}
	for _, g := range cfg.Groups {
		if g.Type == "select" && slices.Contains(g.Members, target) {
			return g.ID, true
		}
	}
	return "", false
}

// RunNetworkAutomation listens for Windows power-resume and network change events,
// feeding debounced triggers to both TUN self-healing (2.5s) and auto-scenes (3s).
func (s *Session) RunNetworkAutomation(ctx context.Context) {
	_, _, _ = s.evaluateCurrentScene(ctx, false)
	events := netmon.Monitor(ctx)
	s.consumeNetworkEvents(ctx, events, tunHealDefaultDebounce, sceneDefaultDebounce)
}

func (s *Session) consumeNetworkEvents(ctx context.Context, events <-chan netmon.Event, healDelay, sceneDelay time.Duration) {
	delay := max(healDelay, sceneDelay)
	if delay <= 0 {
		delay = tunHealDefaultDebounce
	}
	var timer *time.Timer
	var timerC <-chan time.Time
	pendingReason := ""
	s.mu.Lock()
	prevHash := s.ensureSceneRuntimeLocked().lastFingerprint.Hash
	s.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			stopTimer(timer)
			return
		case ev, ok := <-events:
			if !ok {
				stopTimer(timer)
				return
			}
			if pendingReason != netmon.ReasonPowerResume {
				pendingReason = ev.Reason
			}
			timer, timerC = resetDebounce(timer, delay)
		case <-timerC:
			timerC = nil
			reason := pendingReason
			pendingReason = ""
			if reason != "" {
				prevHash = s.handleNetworkEventBatch(ctx, reason, prevHash)
				if retry := s.pendingTunHealRetryDelay(); retry > 0 {
					pendingReason = netmon.ReasonPowerResume
					timer, timerC = resetDebounce(timer, retry)
				}
			}
		}
	}
}

func (s *Session) handleNetworkEventBatch(ctx context.Context, reason, prevHash string) string {
	s.mu.Lock()
	rt := s.ensureSceneRuntimeLocked()
	if prevHash == "" {
		prevHash = rt.lastFingerprint.Hash
	}
	rt.request++
	request, fingerprint, tunEnabled := rt.request, rt.fingerprintFn, s.config.Inbound.Tun.Enabled
	s.mu.Unlock()
	evalCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	fp := fingerprint()
	_, reconfigured, _ := s.evaluateObservedScene(evalCtx, fp, false, request)
	cancel()
	fpChanged := prevHash != "" && fp.Hash != "" && fp.Hash != prevHash
	if reason == netmon.ReasonPowerResume && !tunEnabled {
		if err := s.refreshOwnedProxyAfterWake(); err != nil {
			s.AppendAppLog("warn", fmt.Sprintf("[系统代理恢复] 唤醒后刷新失败：%v", err))
		}
	}
	if tunEnabled {
		s.healTunAfterNetworkBatch(ctx, reason, fp, fpChanged, reconfigured)
	}
	if fp.Hash != "" {
		return fp.Hash
	}
	return prevHash
}

func (s *Session) healTunAfterNetworkBatch(ctx context.Context, reason string, fp netmon.NetworkFingerprint, fpChanged, reconfigured bool) {
	h := s.ensureTunHealer()
	if reason == netmon.ReasonPowerResume && fp.Hash == "" {
		h.queueHeal(reason)
		return
	}
	if reconfigured {
		return
	}
	needsHeal := reason == netmon.ReasonPowerResume || fpChanged || !s.isTunAdapterHealthy() || !s.isCoreResponsive(ctx) || h.healPending()
	if !needsHeal {
		return
	}
	if fp.Hash == "" {
		h.queueHeal(reason)
		return
	}
	healReason := h.pendingHealReason(reason)
	healCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_ = s.HealTunOnNetworkEvent(healCtx, healReason)
}

func (s *Session) pendingTunHealRetryDelay() time.Duration {
	h := s.ensureTunHealer()
	return h.pendingRetryDelay(h.now())
}

func resetDebounce(t *time.Timer, d time.Duration) (*time.Timer, <-chan time.Time) {
	if t == nil {
		t = time.NewTimer(d)
		return t, t.C
	}
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
	return t, t.C
}

func stopTimer(t *time.Timer) {
	if t != nil {
		t.Stop()
	}
}
