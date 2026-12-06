package compile

import (
	"ferry/internal/routing"
	"ferry/internal/spec"
	specpolicy "ferry/internal/spec/policy"
	"path/filepath"
	"regexp"
	"strings"
)

// RuleMeta aligns 1-to-1 with the compiled route.rules slice for hit attribution.
type RuleMeta struct {
	RuleID   string
	RuleName string
	Kind     string // system, mode, resolve, or rule
}

func compileRoute(s spec.RunSpec) (map[string]any, error) {
	rules := []any{
		map[string]any{"action": "sniff", "timeout": "100ms"},
		map[string]any{"protocol": []string{"dns"}, "action": "hijack-dns"},
	}
	if pat := xrayBridgeBypassPattern(s); pat != "" {
		rules = append(rules, map[string]any{"process_path_regex": []string{pat}, "action": "route", "outbound": "__direct"})
	}
	rules = append(rules, compileExtraInboundRules(s)...)
	rules = append(rules,
		map[string]any{"clash_mode": "direct", "action": "route", "outbound": "__direct"},
		map[string]any{"clash_mode": "global", "action": "route", "outbound": defaultProxy(s)},
	)
	for _, r := range orderedRules(s.Rules) {
		if !r.Enabled {
			continue
		}
		expanded, err := compileSingleRule(s, r)
		if err != nil {
			return nil, err
		}
		rules = append(rules, expanded...)
		if r.ID == spec.BuiltinLANRuleID {
			rules = append(rules, compilePrivacyGuardRules(s)...)
		}
	}
	route := map[string]any{"final": defaultProxy(s), "default_domain_resolver": "__dns_direct", "rules": rules}
	if s.Route.DefaultInterface != "" {
		route["default_interface"] = s.Route.DefaultInterface
	} else if s.Inbound.Tun.Enabled {
		route["auto_detect_interface"] = true
	}
	return route, nil
}

func compilePrivacyGuardRules(s spec.RunSpec) []any {
	var out []any
	if s.Inbound.Tun.Enabled && s.DNS.Strategy == "ipv4_only" {
		out = append(out, map[string]any{"ip_version": 6, "action": "reject"})
	}
	if s.Route.BlockQUIC {
		out = append(out, map[string]any{"network": []string{"udp"}, "port": []uint16{443}, "action": "reject"})
	}
	if s.Route.BlockWebRTC {
		out = append(out, map[string]any{"network": []string{"udp"}, "port": []uint16{3478, 5349, 19302}, "action": "reject"})
	}
	return out
}

func compileSingleRule(s spec.RunSpec, r spec.Rule) ([]any, error) {
	out := make([]any, 0, 3)
	if rejectQUIC, err := routing.BuildRejectQUIC(s, r); err != nil {
		return nil, err
	} else if rejectQUIC != nil {
		out = append(out, rejectQUIC)
	}
	if resolve, err := routing.BuildResolve(s, r); err != nil {
		return nil, err
	} else if resolve != nil {
		out = append(out, resolve)
	}
	compiled, err := routing.Build(s, r)
	if err != nil {
		return nil, err
	}
	return append(out, compiled), nil
}

func compileExtraInboundRules(s spec.RunSpec) []any {
	out := make([]any, 0, len(s.Inbound.ExtraInbounds))
	for _, b := range s.Inbound.ExtraInbounds {
		if !b.Enabled {
			continue
		}
		rule := map[string]any{"inbound": []string{ExtraInboundTag(b.ID)}}
		switch b.Target {
		case "block":
			rule["action"] = "reject"
		case "direct":
			rule["action"] = "route"
			rule["outbound"] = "__direct"
		default:
			rule["action"] = "route"
			rule["outbound"] = routing.OutboundTag(s, b.Target)
		}
		out = append(out, rule)
	}
	return out
}

// CompiledRuleMeta returns metadata aligned 1-to-1 with compileRoute's rules list.
func CompiledRuleMeta(s spec.RunSpec) []RuleMeta {
	meta := []RuleMeta{
		{Kind: "system", RuleName: "协议探测"},
		{Kind: "system", RuleName: "DNS 劫持"},
	}
	if xrayBridgeBypassPattern(s) != "" {
		meta = append(meta, RuleMeta{Kind: "system", RuleName: "Xray 辅核直连豁免"})
	}
	for _, b := range s.Inbound.ExtraInbounds {
		if !b.Enabled {
			continue
		}
		meta = append(meta, RuleMeta{Kind: "inbound", RuleID: ExtraInboundTag(b.ID), RuleName: "入站端口: " + b.Name})
	}
	meta = append(meta,
		RuleMeta{Kind: "mode", RuleName: "直连模式"},
		RuleMeta{Kind: "mode", RuleName: "全局模式"},
	)
	for _, r := range orderedRules(s.Rules) {
		if !r.Enabled {
			continue
		}
		if routing.NeedsRejectQUIC(r) {
			meta = append(meta, RuleMeta{Kind: "rule", RuleID: r.ID, RuleName: r.Name + " (屏蔽 QUIC)"})
		}
		if routing.NeedsResolve(r) {
			meta = append(meta, RuleMeta{Kind: "resolve", RuleID: r.ID, RuleName: r.Name})
		}
		meta = append(meta, RuleMeta{Kind: "rule", RuleID: r.ID, RuleName: r.Name})
		if r.ID == spec.BuiltinLANRuleID {
			meta = append(meta, privacyGuardMeta(s)...)
		}
	}
	return meta
}

func privacyGuardMeta(s spec.RunSpec) []RuleMeta {
	var out []RuleMeta
	if s.Inbound.Tun.Enabled && s.DNS.Strategy == "ipv4_only" {
		out = append(out, RuleMeta{Kind: "system", RuleName: "阻止 IPv6 泄漏"})
	}
	if s.Route.BlockQUIC {
		out = append(out, RuleMeta{Kind: "system", RuleName: "屏蔽代理 QUIC (UDP 443)"})
	}
	if s.Route.BlockWebRTC {
		out = append(out, RuleMeta{Kind: "system", RuleName: "屏蔽 WebRTC STUN 泄漏"})
	}
	return out
}

func xrayBridgeBypassPattern(s spec.RunSpec) string {
	if !s.XrayBridge.Enabled {
		return ""
	}
	clean := filepath.Clean(strings.TrimSpace(s.XrayBridge.BinaryPath))
	if clean == "" || clean == "." {
		return ""
	}
	for _, n := range s.Nodes {
		if specpolicy.NeedsXrayBridge(n.Outbound) {
			return "(?i)^" + regexp.QuoteMeta(clean) + "$"
		}
	}
	return ""
}

// Old saved configurations may omit one or both defaults. Validation guarantees
// any present defaults are unmodified; synthesize each exactly once here.
func orderedRules(rules []spec.Rule) []spec.Rule {
	defaults := spec.DefaultRules()
	result := make([]spec.Rule, 0, len(rules)+2)
	result = append(result, defaults[0])
	for _, r := range rules {
		if r.ID != spec.BuiltinLANRuleID && r.ID != spec.BuiltinDefaultRuleID {
			result = append(result, r)
		}
	}
	return append(result, defaults[1])
}
