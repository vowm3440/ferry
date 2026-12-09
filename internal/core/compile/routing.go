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

// routeTable keeps the matcher and its attribution together at every insertion.
type routeTable struct {
	rules []any
	meta  []RuleMeta
}

func (t *routeTable) add(rule map[string]any, meta RuleMeta) {
	t.rules = append(t.rules, rule)
	t.meta = append(t.meta, meta)
}

func (t *routeTable) system(rule map[string]any, name string) {
	t.add(rule, RuleMeta{Kind: "system", RuleName: name})
}

func compileRoute(s spec.RunSpec) (map[string]any, []RuleMeta, error) {
	table, err := buildRouteTable(s)
	if err != nil {
		return nil, nil, err
	}
	route := map[string]any{"final": defaultProxy(s), "default_domain_resolver": "__dns_direct", "rules": table.rules}
	if s.Route.DefaultInterface != "" {
		route["default_interface"] = s.Route.DefaultInterface
	} else if s.Inbound.Tun.Enabled {
		route["auto_detect_interface"] = true
	}
	return route, table.meta, nil
}

func buildRouteTable(s spec.RunSpec) (routeTable, error) {
	var t routeTable
	t.addBindings(s, true)
	t.system(map[string]any{"action": "sniff", "timeout": "100ms"}, "协议探测")
	t.system(map[string]any{"protocol": []string{"dns"}, "action": "hijack-dns"}, "DNS 劫持")
	t.addGuards(ipv6Guards(s))
	if pat := xrayBridgeBypassPattern(s); pat != "" && s.Inbound.Tun.Enabled {
		t.system(map[string]any{"inbound": []string{"__tun"}, "process_path_regex": []string{pat}, "action": "route", "outbound": "__direct"}, "Xray 辅核直连豁免")
	}
	t.addGuards(udpGuards(s))
	t.addBindings(s, false)
	t.add(map[string]any{"clash_mode": "direct", "action": "route", "outbound": "__direct"}, RuleMeta{Kind: "mode", RuleName: "直连模式"})
	t.add(map[string]any{"clash_mode": "global", "action": "route", "outbound": defaultProxy(s)}, RuleMeta{Kind: "mode", RuleName: "全局模式"})
	for _, r := range orderedRules(s.Rules) {
		if r.Enabled {
			if err := t.addUserRule(s, r); err != nil {
				return routeTable{}, err
			}
		}
	}
	return t, nil
}

func (t *routeTable) addGuards(guards []PrivacyGuard) {
	for _, guard := range guards {
		t.add(guard.Rule, RuleMeta{Kind: "guard", RuleName: guard.Name})
	}
}

func (t *routeTable) addBindings(s spec.RunSpec, blocked bool) {
	for _, b := range s.Inbound.ExtraInbounds {
		if !b.Enabled || (b.Target == "block") != blocked {
			continue
		}
		tag := ExtraInboundTag(b.ID)
		rule := map[string]any{"inbound": []string{tag}, "action": "reject"}
		if !blocked {
			rule["action"] = "route"
			if b.Target == "direct" {
				rule["outbound"] = "__direct"
			} else {
				rule["outbound"] = routing.OutboundTag(s, b.Target)
			}
		}
		t.add(rule, RuleMeta{Kind: "inbound", RuleID: tag, RuleName: "入站端口: " + b.Name})
	}
}

func (t *routeTable) addUserRule(s spec.RunSpec, r spec.Rule) error {
	reject, err := routing.BuildRejectQUIC(s, r)
	if err != nil {
		return err
	}
	if reject != nil {
		t.add(reject, RuleMeta{Kind: "rule", RuleID: r.ID, RuleName: r.Name + " (屏蔽 QUIC)"})
	}
	resolve, err := routing.BuildResolve(s, r)
	if err != nil {
		return err
	}
	if resolve != nil {
		t.add(resolve, RuleMeta{Kind: "resolve", RuleID: r.ID, RuleName: r.Name})
	}
	rule, err := routing.Build(s, r)
	if err != nil {
		return err
	}
	t.add(rule, RuleMeta{Kind: "rule", RuleID: r.ID, RuleName: r.Name})
	return nil
}

// CompiledRuleMeta returns metadata for a validated specification.
func CompiledRuleMeta(s spec.RunSpec) []RuleMeta {
	table, _ := buildRouteTable(s)
	return table.meta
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
