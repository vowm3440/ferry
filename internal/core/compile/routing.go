package compile

import (
	"ferry/internal/routing"
	"ferry/internal/spec"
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
	rules = append(rules, compileExtraInboundRules(s)...)
	rules = append(rules,
		map[string]any{"clash_mode": "direct", "action": "route", "outbound": "__direct"},
		map[string]any{"clash_mode": "global", "action": "route", "outbound": defaultProxy(s)},
	)
	for _, r := range orderedRules(s.Rules) {
		if !r.Enabled {
			continue
		}
		resolve, err := routing.BuildResolve(s, r)
		if err != nil {
			return nil, err
		}
		if resolve != nil {
			rules = append(rules, resolve)
		}
		compiled, err := routing.Build(s, r)
		if err != nil {
			return nil, err
		}
		rules = append(rules, compiled)
	}
	route := map[string]any{"final": defaultProxy(s), "default_domain_resolver": "__dns_direct", "rules": rules}
	if s.Inbound.Tun.Enabled {
		route["auto_detect_interface"] = true
	}
	return route, nil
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
		if routing.NeedsResolve(r) {
			meta = append(meta, RuleMeta{Kind: "resolve", RuleID: r.ID, RuleName: r.Name})
		}
		meta = append(meta, RuleMeta{Kind: "rule", RuleID: r.ID, RuleName: r.Name})
	}
	return meta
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
