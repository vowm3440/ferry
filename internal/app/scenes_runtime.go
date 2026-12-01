package app

import (
	"context"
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
	AutoEnabled     bool                      `json:"autoEnabled"`
	Paused          bool                      `json:"paused"`
	ManualOverride  bool                      `json:"manualOverride"`
	ActiveSceneID   string                    `json:"activeSceneId,omitempty"`
	ActiveSceneName string                    `json:"activeSceneName,omitempty"`
	Network         netmon.NetworkFingerprint `json:"network"`
}

type sceneRuntime struct {
	paused             bool
	manualOverrideHash string
	lastEvaluatedHash  string
	activeSceneID      string
	activeSceneName    string
	lastFingerprint    netmon.NetworkFingerprint
	fingerprintFn      func() netmon.NetworkFingerprint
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
	if rt.lastFingerprint.Hash != "" {
		rt.manualOverrideHash = rt.lastFingerprint.Hash
		return s.buildSceneStatusLocked(), true
	}
	return SceneStatus{}, false
}

func (s *Session) emitSceneStatus(status SceneStatus, ok bool) {
	if ok {
		s.emit("scene:status", status)
	}
}

func (s *Session) buildSceneStatusLocked() SceneStatus {
	rt := s.ensureSceneRuntimeLocked()
	fp := rt.lastFingerprint
	if fp.Subnets == nil {
		fp.Subnets = []string{}
	}
	if fp.Gateways == nil {
		fp.Gateways = []string{}
	}
	return SceneStatus{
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
	fn := sc.session.ensureSceneRuntimeLocked().fingerprintFn
	sc.session.mu.Unlock()
	fp := fn()
	sc.session.mu.Lock()
	sc.session.ensureSceneRuntimeLocked().lastFingerprint = fp
	sc.session.mu.Unlock()
	return fp, nil
}

func (sc *Scenes) SetPaused(ctx context.Context, paused bool) (SceneStatus, error) {
	sc.session.mu.Lock()
	rt := sc.session.ensureSceneRuntimeLocked()
	rt.paused = paused
	if !paused {
		rt.manualOverrideHash = ""
	}
	status := sc.session.buildSceneStatusLocked()
	sc.session.mu.Unlock()
	sc.session.emit("scene:status", status)
	if !paused {
		fp := rt.fingerprintFn()
		return sc.session.EvaluateScene(ctx, fp, true)
	}
	return status, nil
}

func (sc *Scenes) EvaluateNow(ctx context.Context) (SceneStatus, error) {
	sc.session.mu.Lock()
	rt := sc.session.ensureSceneRuntimeLocked()
	rt.manualOverrideHash = ""
	fn := rt.fingerprintFn
	sc.session.mu.Unlock()
	return sc.session.EvaluateScene(ctx, fn(), true)
}

// EvaluateScene matches network scenes against fp and applies actions if allowed.
func (s *Session) EvaluateScene(ctx context.Context, fp netmon.NetworkFingerprint, force bool) (SceneStatus, error) {
	status, _, err := s.evaluateSceneWithOutcome(ctx, fp, force)
	return status, err
}

func (s *Session) evaluateSceneWithOutcome(ctx context.Context, fp netmon.NetworkFingerprint, force bool) (SceneStatus, bool, error) {
	s.mu.Lock()
	rt := s.ensureSceneRuntimeLocked()
	rt.lastFingerprint = fp
	if fp.Hash != rt.manualOverrideHash {
		rt.manualOverrideHash = ""
	}
	if !s.settings.AutoSceneEnabled || rt.paused || (!force && rt.manualOverrideHash == fp.Hash) {
		status := s.buildSceneStatusLocked()
		s.mu.Unlock()
		s.emit("scene:status", status)
		return status, false, nil
	}
	if !force && fp.Hash == rt.lastEvaluatedHash {
		status := s.buildSceneStatusLocked()
		s.mu.Unlock()
		return status, false, nil
	}
	rt.lastEvaluatedHash = fp.Hash
	matched := MatchNetworkScene(s.settings.Scenes, fp)
	if matched == nil {
		rt.activeSceneID, rt.activeSceneName = "", ""
		status := s.buildSceneStatusLocked()
		s.mu.Unlock()
		s.emit("scene:status", status)
		return status, false, nil
	}
	sceneCopy := *matched
	rt.activeSceneID, rt.activeSceneName = sceneCopy.ID, sceneCopy.Name
	status := s.buildSceneStatusLocked()
	s.mu.Unlock()
	reconfigured, applyErr := s.applySceneActions(ctx, sceneCopy)
	s.AppendAppLog("info", fmt.Sprintf("[网络场景] 命中场景「%s」(SSID=%s)", sceneCopy.Name, fp.SSID))
	s.emit("scene:status", status)
	return status, reconfigured, applyErr
}

func (s *Session) applySceneActions(ctx context.Context, sc NetworkScene) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.snapshot()
	needReconfigure := applySceneConfigToggles(&next, sc)
	targetCoreMode, tunChanged := applySceneProxyMode(&next, sc, s.canEnableTunForScene)
	if tunChanged {
		needReconfigure = true
	}
	if targetCoreMode != "" && targetCoreMode != next.Config.Mode {
		next.Config.Mode = targetCoreMode
	}
	selectedGroup, selectedChanged := applyScenePrimaryOutbound(&next, sc.PrimaryOutbound)
	running := s.state(ctx).Status == "running"
	if needReconfigure {
		if err := s.reconfigure(ctx, next); err != nil {
			return false, err
		}
	} else {
		if targetCoreMode != "" && running {
			_ = s.remote.SetMode(ctx, targetCoreMode)
		}
		if targetCoreMode != "" || selectedChanged {
			_ = s.commit(next)
		}
		if selectedGroup != "" && running {
			_ = s.remote.SelectNode(ctx, selectedGroup, sc.PrimaryOutbound)
		}
	}
	s.applySceneProxySwitchLocked(ctx, sc)
	return needReconfigure, nil
}

func applySceneProxyMode(next *savedSession, sc NetworkScene, canEnableTun func() bool) (string, bool) {
	switch sc.ProxyMode {
	case "direct":
		return "direct", false
	case "system":
		if next.Config.Inbound.Tun.Enabled {
			next.Config.Inbound.Tun.Enabled = false
			return "rule", true
		}
		return "rule", false
	case "tun":
		if !next.Config.Inbound.Tun.Enabled && canEnableTun() {
			next.Config.Inbound.Tun.Enabled = true
			return "rule", true
		}
		return "rule", false
	default:
		return "", false
	}
}

func applyScenePrimaryOutbound(next *savedSession, target string) (string, bool) {
	if target == "" {
		return "", false
	}
	groupID, ok := findSelectGroupInSpec(next.Config, target)
	if !ok {
		return "", false
	}
	if next.Selected == nil {
		next.Selected = map[string]string{}
	}
	if next.Selected[groupID] == target {
		return groupID, false
	}
	next.Selected[groupID] = target
	return groupID, true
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

func (s *Session) canEnableTunForScene() bool {
	if s.serviceCtrl == nil {
		return false
	}
	st, err := s.serviceCtrl.Status()
	return err == nil && st.Installed && st.Running && !st.NeedsRepair
}

func (s *Session) applySceneProxySwitchLocked(ctx context.Context, sc NetworkScene) {
	running := s.state(ctx).Status == "running"
	if s.proxy == nil {
		return
	}
	if sc.ProxyMode == "system" && running {
		_ = s.proxy.Enable(int(s.config.Inbound.MixedPort))
	} else if sc.ProxyMode == "direct" || sc.ProxyMode == "tun" {
		_ = s.proxy.Disable()
	}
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
	s.mu.Lock()
	fpFn := s.ensureSceneRuntimeLocked().fingerprintFn
	s.mu.Unlock()
	_, _ = s.EvaluateScene(ctx, fpFn(), false)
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
			}
		}
	}
}

func (s *Session) handleNetworkEventBatch(ctx context.Context, reason, prevHash string) string {
	s.mu.Lock()
	rt := s.ensureSceneRuntimeLocked()
	fpFn := rt.fingerprintFn
	if prevHash == "" {
		prevHash = rt.lastFingerprint.Hash
	}
	s.mu.Unlock()
	fp := fpFn()
	evalCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, reconfigured, _ := s.evaluateSceneWithOutcome(evalCtx, fp, false)
	cancel()
	fpChanged := prevHash != "" && fp.Hash != "" && fp.Hash != prevHash
	needsHeal := reason == netmon.ReasonPowerResume || fpChanged || !s.isTunAdapterHealthy() || !s.isCoreResponsive(ctx)
	if !reconfigured && needsHeal {
		healCtx, healCancel := context.WithTimeout(ctx, 15*time.Second)
		_ = s.HealTunOnNetworkEvent(healCtx, reason)
		healCancel()
	}
	if fp.Hash != "" {
		return fp.Hash
	}
	return prevHash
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
