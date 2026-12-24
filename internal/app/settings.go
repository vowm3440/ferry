package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"ferry/internal/ipc"
	"ferry/internal/release"
	"ferry/internal/spec"
)

type Settings struct{ session *Session }

// Older desktop clients reconstruct settings without omhyBridge. Distinguish
// that omission from an explicit reset, including when loading strict backups.
func (v *SettingsValue) UnmarshalJSON(data []byte) error {
	type plain SettingsValue
	wire := struct {
		*plain
		OMHY        *spec.XrayBridgeConfig `json:"omhyBridge"`
		AdFiltering json.RawMessage        `json:"adFiltering"`
	}{plain: (*plain)(v)}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return err
	}
	v.omhyBridgeOmitted = wire.OMHY == nil
	v.adFilteringOmitted = wire.AdFiltering == nil
	if wire.AdFiltering != nil {
		adDecoder := json.NewDecoder(bytes.NewReader(wire.AdFiltering))
		adDecoder.DisallowUnknownFields()
		if err := adDecoder.Decode(&v.AdFiltering); err != nil {
			return err
		}
	}
	if wire.OMHY != nil {
		v.OMHYBridge = *wire.OMHY
	}
	return nil
}

func defaultSettings() SettingsValue {
	v := SettingsValue{Lightweight: true, Language: "zh-CN", Theme: "system", SubscriptionUA: "clash.meta", SubscriptionUpdateHours: 24, RuleSetUpdateHours: 24, UpdateChannel: release.DefaultUpdateChannel(), ClashAPIMode: "random"}
	return fromSpec(v, spec.Default())
}

func cloneDNSServers(servers []spec.DNSServer) []spec.DNSServer {
	if len(servers) == 0 {
		return []spec.DNSServer{}
	}
	return slices.Clone(servers)
}

func cloneDNSRules(rules []spec.DNSRule) []spec.DNSRule {
	if len(rules) == 0 {
		return []spec.DNSRule{}
	}
	out := make([]spec.DNSRule, len(rules))
	for i, r := range rules {
		r.Domains = slices.Clone(r.Domains)
		if r.Domains == nil {
			r.Domains = []string{}
		}
		out[i] = r
	}
	return out
}

func cloneDNSHosts(hosts []spec.HostEntry) []spec.HostEntry {
	if len(hosts) == 0 {
		return []spec.HostEntry{}
	}
	out := make([]spec.HostEntry, len(hosts))
	for i, h := range hosts {
		h.IPs = slices.Clone(h.IPs)
		if h.IPs == nil {
			h.IPs = []string{}
		}
		out[i] = h
	}
	return out
}

func cloneExtraInbounds(items []spec.PortBinding) []spec.PortBinding {
	if len(items) == 0 {
		return []spec.PortBinding{}
	}
	return slices.Clone(items)
}

func fromSpec(v SettingsValue, s spec.RunSpec) SettingsValue {
	v.MixedPort = int(s.Inbound.MixedPort)
	v.AllowLAN = s.Inbound.AllowLAN
	v.ExtraInbounds = cloneExtraInbounds(s.Inbound.ExtraInbounds)
	v.Tun = TunSettings{
		Stack: s.Inbound.Tun.Stack, StrictRoute: s.Inbound.Tun.StrictRoute, DNSMode: s.Inbound.Tun.DNSMode,
		Excludes: slices.Clone(s.Inbound.Tun.Excludes), MTU: s.Inbound.Tun.MTU, FakeIP: s.DNS.Mode == "fakeip",
	}
	if v.Tun.Excludes == nil {
		v.Tun.Excludes = []string{}
	}
	v.DNS = DNSSettings{
		Remote: s.DNS.Remote, Direct: s.DNS.Direct, Strategy: s.DNS.Strategy,
		Servers: cloneDNSServers(s.DNS.Servers), Rules: cloneDNSRules(s.DNS.Rules),
		Hosts: cloneDNSHosts(s.DNS.Hosts), FakeIPFilter: cloneStrings(s.DNS.FakeIPFilter),
		AutoDHCPDNS: s.DNS.AutoDHCPDNS,
	}
	v.AdFiltering = cloneAdFiltering(s.AdFiltering)
	v.BlockQUIC = s.Route.BlockQUIC
	v.BlockWebRTC = s.Route.BlockWebRTC
	v.DefaultInterface = s.Route.DefaultInterface
	v.XrayBridge = s.XrayBridge
	v.OMHYBridge = s.OMHYBridge
	v.OMHYBundledReady = false
	v.omhyBridgeOmitted = false
	if v.RuleSetUpdateHours == 0 {
		v.RuleSetUpdateHours = 24
	}
	v.LogLevel = s.Log.Level
	return v
}

func cloneStrings(items []string) []string {
	if len(items) == 0 {
		return []string{}
	}
	return slices.Clone(items)
}

func (s *Settings) Get(context.Context) (SettingsValue, error) {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	v := s.session.settings
	v.ExtraInbounds = cloneExtraInbounds(v.ExtraInbounds)
	restoreInboundTargets(v.ExtraInbounds, s.session.declarations.InboundTargets)
	v.Scenes = cloneScenes(v.Scenes)
	v.Tun.Excludes = slices.Clone(v.Tun.Excludes)
	v.DNS.Servers = cloneDNSServers(v.DNS.Servers)
	v.DNS.Rules = cloneDNSRules(v.DNS.Rules)
	v.DNS.Hosts = cloneDNSHosts(v.DNS.Hosts)
	v.DNS.FakeIPFilter = cloneStrings(v.DNS.FakeIPFilter)
	v.AdFiltering = cloneAdFiltering(v.AdFiltering)
	if v.RuleSetUpdateHours == 0 {
		v.RuleSetUpdateHours = 24
	}
	v.OMHYBundledReady = s.session.omhyBundledReady()
	return v, nil
}

// SetLanguage persists the UI language immediately without stopping or reloading the core.
func (s *Settings) SetLanguage(_ context.Context, lang string) error {
	if lang != "zh-CN" && lang != "en-US" {
		return errors.New("语言设置无效")
	}
	s.session.mu.Lock()
	if s.session.settings.Language == lang && s.session.bootPrefs.LanguageChosen {
		s.session.mu.Unlock()
		return nil
	}
	next := s.session.snapshot()
	next.Settings.Language = lang
	next.BootPreferences.LanguageChosen = true
	langHook := s.session.languageHook
	err := s.session.commit(next)
	s.session.mu.Unlock()
	if err != nil {
		return err
	}
	if langHook != nil {
		langHook(lang)
	}
	return nil
}

// SetTheme persists the UI theme immediately without stopping or reloading the core.
func (s *Settings) SetTheme(_ context.Context, theme string) error {
	if theme != "system" && theme != "dark" && theme != "light" {
		return errors.New("主题设置无效")
	}
	s.session.mu.Lock()
	if s.session.settings.Theme == theme && s.session.bootPrefs.ThemeChosen {
		s.session.mu.Unlock()
		return nil
	}
	next := s.session.snapshot()
	next.Settings.Theme = theme
	next.BootPreferences.ThemeChosen = true
	err := s.session.commit(next)
	s.session.mu.Unlock()
	return err
}

func (s *Settings) Set(ctx context.Context, v SettingsValue) error {
	if err := validateSettings(v); err != nil {
		return err
	}
	v = normalizeSettingsInput(v)
	s.session.mu.Lock()
	next := s.session.declaredSnapshot()
	if v.omhyBridgeOmitted {
		v.OMHYBridge = next.Config.OMHYBridge
		v.omhyBridgeOmitted = false
	}
	if v.adFilteringOmitted {
		v.AdFiltering = cloneAdFiltering(next.Config.AdFiltering)
		v.adFilteringOmitted = false
	}
	if v.Theme != next.Settings.Theme {
		next.BootPreferences.ThemeChosen = true
	}
	if v.Language != next.Settings.Language {
		next.BootPreferences.LanguageChosen = true
	}
	next.Config, next.Settings = applySettingsToConfig(next.Config, v), v
	if err := projectReferences(&next); err != nil {
		s.session.mu.Unlock()
		return err
	}
	syncInheritedSubUA(&next)
	prevPort := s.session.config.Inbound.MixedPort
	lightweightChanged, langChanged := v.Lightweight != s.session.settings.Lightweight, v.Language != s.session.settings.Language
	hook, langHook := s.session.lightweightHook, s.session.languageHook
	err := s.applySettingsLocked(ctx, next, v.AutoStart, prevPort)
	s.session.mu.Unlock()
	if err != nil {
		return err
	}
	if lightweightChanged && hook != nil {
		_ = hook(v.Lightweight)
	}
	if langChanged && langHook != nil {
		langHook(v.Language)
	}
	if mirror, ok := s.session.remote.(ipc.RuleSetMirrorManager); ok {
		_ = mirror.RuleSetSetMirror(ctx, v.GitHubMirror)
	}
	return nil
}

func (s *Settings) applySettingsLocked(ctx context.Context, next savedSession, autoStart bool, prevPort uint16) error {
	if sameRunSpecJSON(s.session.config, next.Config) {
		return s.commitSettingsWithAutoStart(next, autoStart)
	}
	if err := s.applyAutoStartChange(autoStart); err != nil {
		return err
	}
	if err := s.session.reconfigure(ctx, next); err != nil {
		if s.session.autoStart != nil && autoStart != s.session.settings.AutoStart {
			_ = s.session.autoStart.Set(s.session.settings.AutoStart)
		}
		return err
	}
	if prevPort != next.Config.Inbound.MixedPort && s.session.proxy != nil {
		if on, _, err := s.session.proxy.Status(); err == nil && on {
			_ = s.session.proxy.Enable(int(next.Config.Inbound.MixedPort))
		}
	}
	return nil
}

func sameRunSpecJSON(a, b spec.RunSpec) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	oldBytes, _ := json.Marshal(a)
	newBytes, _ := json.Marshal(b)
	return bytes.Equal(oldBytes, newBytes)
}

func (s *Settings) applyAutoStartChange(autoStart bool) error {
	if s.session.autoStart != nil && autoStart != s.session.settings.AutoStart {
		return s.session.autoStart.Set(autoStart)
	}
	return nil
}

func normalizeSettingsInput(v SettingsValue) SettingsValue {
	v.ExtraInbounds = cloneExtraInbounds(v.ExtraInbounds)
	v.Scenes = cloneScenes(v.Scenes)
	v.Tun.Excludes = slices.Clone(v.Tun.Excludes)
	if v.Tun.Excludes == nil {
		v.Tun.Excludes = []string{}
	}
	v.DNS.Servers = cloneDNSServers(v.DNS.Servers)
	v.DNS.Rules = cloneDNSRules(v.DNS.Rules)
	v.DNS.Hosts = cloneDNSHosts(v.DNS.Hosts)
	v.DNS.FakeIPFilter = cloneStrings(v.DNS.FakeIPFilter)
	v.AdFiltering = cloneAdFiltering(v.AdFiltering)
	v.DefaultInterface = strings.TrimSpace(v.DefaultInterface)
	for _, bridge := range []*spec.XrayBridgeConfig{&v.XrayBridge, &v.OMHYBridge} {
		bridge.BinaryPath = strings.TrimSpace(bridge.BinaryPath)
		bridge.SHA256 = strings.ToLower(strings.TrimSpace(bridge.SHA256))
	}
	v.OMHYBundledReady = false
	if v.RuleSetUpdateHours == 0 {
		v.RuleSetUpdateHours = 24
	}
	v.GitHubMirror = normalizeGitHubMirror(v.GitHubMirror)
	return v
}

func applySettingsToConfig(config spec.RunSpec, v SettingsValue) spec.RunSpec {
	config.Inbound.MixedPort = uint16(v.MixedPort)
	config.Inbound.AllowLAN = v.AllowLAN
	config.Inbound.ExtraInbounds = cloneExtraInbounds(v.ExtraInbounds)
	tun := config.Inbound.Tun
	tun.Stack = v.Tun.Stack
	tun.StrictRoute = v.Tun.StrictRoute
	tun.DNSMode = v.Tun.DNSMode
	tun.Excludes = slices.Clone(v.Tun.Excludes)
	tun.MTU = v.Tun.MTU
	config.Inbound.Tun = tun
	route := config.Route
	route.BlockQUIC = v.BlockQUIC
	route.BlockWebRTC = v.BlockWebRTC
	route.DefaultInterface = strings.TrimSpace(v.DefaultInterface)
	config.Route = route
	config.XrayBridge = v.XrayBridge
	config.OMHYBridge = v.OMHYBridge
	dns := config.DNS
	dns.Mode = "redirhost"
	dns.Remote = v.DNS.Remote
	dns.Direct = v.DNS.Direct
	dns.Strategy = v.DNS.Strategy
	dns.Servers = cloneDNSServers(v.DNS.Servers)
	dns.Rules = cloneDNSRules(v.DNS.Rules)
	dns.Hosts = cloneDNSHosts(v.DNS.Hosts)
	dns.FakeIPFilter = cloneStrings(v.DNS.FakeIPFilter)
	dns.AutoDHCPDNS = v.DNS.AutoDHCPDNS
	if v.Tun.FakeIP {
		dns.Mode = "fakeip"
	}
	config.DNS = dns
	config.AdFiltering = cloneAdFiltering(v.AdFiltering)
	config.Log.Level = v.LogLevel
	return config
}

func cloneAdFiltering(value *spec.AdFilteringConfig) *spec.AdFilteringConfig {
	if value == nil {
		return nil
	}
	copy := *value
	copy.Categories = slices.Clone(value.Categories)
	copy.AllowDomains = slices.Clone(value.AllowDomains)
	copy.CustomBlockDomains = slices.Clone(value.CustomBlockDomains)
	copy.CustomLists = slices.Clone(value.CustomLists)
	return &copy
}

func (s *Settings) commitSettingsWithAutoStart(next savedSession, autoStart bool) error {
	if s.session.autoStart != nil && autoStart != s.session.settings.AutoStart {
		if err := s.session.autoStart.Set(autoStart); err != nil {
			return err
		}
		if err := s.session.commit(next); err != nil {
			_ = s.session.autoStart.Set(s.session.settings.AutoStart)
			return err
		}
		return nil
	}
	return s.session.commit(next)
}

func syncInheritedSubUA(state *savedSession) {
	for i := range state.Subs {
		if state.Subs[i].URL != "" && state.Subs[i].CustomUA == "" {
			state.Subs[i].View.UserAgent = state.Settings.SubscriptionUA
		}
	}
}

func validateSettings(v SettingsValue) error {
	if v.MixedPort < 1 || v.MixedPort > 65535 {
		return errors.New("代理端口必须在 1 到 65535 之间")
	}
	if v.Theme != "system" && v.Theme != "light" && v.Theme != "dark" {
		return errors.New("主题设置无效")
	}
	if v.Language != "zh-CN" && v.Language != "en-US" {
		return errors.New("语言设置无效")
	}
	if v.ClashAPIMode != "random" {
		return errors.New("内核控制接口必须使用随机端口")
	}
	if v.SubscriptionUpdateHours < 1 || v.SubscriptionUpdateHours > 720 || len(v.SubscriptionUA) > 256 {
		return errors.New("订阅设置无效")
	}
	if v.RuleSetUpdateHours != 0 && (v.RuleSetUpdateHours < 1 || v.RuleSetUpdateHours > 720) {
		return errors.New("规则集刷新间隔须在 1 到 720 小时之间")
	}
	if !isValidUpdateChannel(v.UpdateChannel) {
		return errors.New("更新通道无效")
	}
	if err := validateGitHubMirror(v.GitHubMirror); err != nil {
		return err
	}
	return validateScenes(v.Scenes)
}

func normalizeGitHubMirror(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.HasSuffix(trimmed, "/") {
		trimmed += "/"
	}
	return trimmed
}

func validateGitHubMirror(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || len(trimmed) > 256 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("GitHub 加速镜像须为有效的公网 HTTPS 前缀（如 https://ghfast.top/）")
	}
	if !isPublicSubscriptionHost(u.Hostname()) {
		return errors.New("GitHub 加速镜像不能指向本机或内网地址")
	}
	return nil
}
