package compile

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"ferry/internal/routing"
	"ferry/internal/spec"

	"github.com/sagernet/sing-box/option"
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

func compileRouteWithApps(s spec.RunSpec, bridges []bridgeBypass, expanded map[string][]string) (option.RouteOptions, []byte, []RuleMeta, error) {
	table, err := buildRouteTableWithApps(s, bridges, expanded)
	if err != nil {
		return option.RouteOptions{}, nil, nil, err
	}
	rules, err := typedRouteRules(table.rules)
	if err != nil {
		return option.RouteOptions{}, nil, nil, err
	}
	rawRoute := map[string]any{
		"final": DefaultProxy(s), "default_domain_resolver": "__dns_direct", "rules": table.rules,
	}
	route := option.RouteOptions{
		Final: DefaultProxy(s), Rules: rules,
		DefaultDomainResolver: &option.DomainResolveOptions{Server: "__dns_direct"},
	}
	if s.Route.DefaultInterface != "" {
		route.DefaultInterface = s.Route.DefaultInterface
		rawRoute["default_interface"] = s.Route.DefaultInterface
	} else if s.Inbound.Tun.Enabled {
		route.AutoDetectInterface = true
		rawRoute["auto_detect_interface"] = true
	}
	rawRouteData, err := json.Marshal(rawRoute)
	if err != nil {
		return option.RouteOptions{}, nil, nil, errors.New("无法生成内核路由配置")
	}
	return route, rawRouteData, table.meta, nil
}

func buildRouteTable(s spec.RunSpec, bridges []bridgeBypass) (routeTable, error) {
	return buildRouteTableWithApps(s, bridges, nil)
}

func buildRouteTableWithApps(s spec.RunSpec, bridges []bridgeBypass, expanded map[string][]string) (routeTable, error) {
	var t routeTable
	t.addBindings(s, true)
	t.system(map[string]any{"action": "sniff", "timeout": "100ms"}, "协议探测")
	t.system(dnsHijackRule(s, bridges), "DNS 劫持")
	t.addGuards(ipv6Guards(s))
	for _, b := range bridges {
		t.system(map[string]any{"inbound": []string{"__tun"}, "process_path_regex": []string{b.pattern}, "action": "route", "outbound": "__direct"}, b.name+" 辅核直连豁免")
	}
	t.addGuards(udpGuards(s))
	t.addBindings(s, false)
	t.add(map[string]any{"clash_mode": "direct", "action": "route", "outbound": "__direct"}, RuleMeta{Kind: "mode", RuleName: "直连模式"})
	if rule := adFilterRouteRule(s); rule != nil {
		t.add(rule, RuleMeta{Kind: "guard", RuleName: "广告与跟踪拦截"})
	}
	if guard, ok := youtubeQUICGuard(s); ok {
		t.add(guard.Rule, RuleMeta{Kind: "guard", RuleName: guard.Name})
	}
	t.add(map[string]any{"clash_mode": "global", "action": "route", "outbound": DefaultProxy(s)}, RuleMeta{Kind: "mode", RuleName: "全局模式"})
	for _, r := range orderedRules(s.Rules) {
		if r.Enabled {
			if err := t.addUserRule(s, r, expanded); err != nil {
				return routeTable{}, err
			}
		}
	}
	return t, nil
}

func dnsHijackRule(s spec.RunSpec, bridges []bridgeBypass) map[string]any {
	protocolDNS := map[string]any{"protocol": []string{"dns"}}
	if !s.Inbound.Tun.Enabled {
		protocolDNS["action"] = "hijack-dns"
		return protocolDNS
	}
	parts := []map[string]any{{"inbound": []string{"__tun"}}, {"port": []uint16{53}}}
	// Port hopping can include UDP/53. Exclude only the pinned processes
	// from the port fallback, keeping sniffed DNS and IPv6 guards intact.
	if len(bridges) != 0 {
		var paths []string
		for _, b := range bridges {
			paths = append(paths, b.pattern)
		}
		parts = append(parts, map[string]any{"process_path_regex": paths, "invert": true})
	}
	tunPort53 := map[string]any{"type": "logical", "mode": "and", "rules": parts}
	return map[string]any{"type": "logical", "mode": "or", "rules": []map[string]any{protocolDNS, tunPort53}, "action": "hijack-dns"}
}

func youtubeQUICGuard(s spec.RunSpec) (PrivacyGuard, bool) {
	if !s.Inbound.Tun.Enabled || s.Route.BlockQUIC {
		return PrivacyGuard{}, false
	}
	return PrivacyGuard{
		Name: "YouTube QUIC TCP Fallback",
		Rule: map[string]any{
			"inbound": []string{"__tun"}, "network": []string{"udp"}, "port": []uint16{443},
			"domain_suffix": youtubeMediaDomains, "action": "reject",
		},
	}, true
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

func (t *routeTable) addUserRule(s spec.RunSpec, r spec.Rule, expanded map[string][]string) error {
	apps, ok := expanded[r.ID]
	if !ok {
		var err error
		apps, err = s.ExpandApps(r.Apps)
		if err != nil {
			return err
		}
	}
	reject := routing.BuildRejectQUICValidated(s, r, apps)
	if reject != nil {
		t.add(reject, RuleMeta{Kind: "rule", RuleID: r.ID, RuleName: r.Name + " (屏蔽 QUIC)"})
	}
	resolve := routing.BuildResolveValidated(s, r, apps)
	if resolve != nil {
		t.add(resolve, RuleMeta{Kind: "resolve", RuleID: r.ID, RuleName: r.Name})
	}
	rule := routing.BuildValidated(s, r, apps)
	t.add(rule, RuleMeta{Kind: "rule", RuleID: r.ID, RuleName: r.Name})
	return nil
}

// CompiledRuleMeta returns metadata for a validated specification.
func CompiledRuleMeta(s spec.RunSpec) []RuleMeta {
	plan, err := Prepare(s)
	if err != nil {
		return nil
	}
	table, _ := buildRouteTableWithApps(s, plan.bridgeBypasses(s), plan.expandedApps)
	return table.meta
}

type bridgeBypass struct{ name, pattern string }

func (plan *Plan) bridgeBypasses(s spec.RunSpec) []bridgeBypass {
	if !s.Inbound.Tun.Enabled {
		return nil
	}
	var out []bridgeBypass
	add := func(path, name string) {
		clean := filepath.Clean(strings.TrimSpace(path))
		out = append(out, bridgeBypass{name, "(?i)^" + regexp.QuoteMeta(clean) + "$"})
	}
	if len(plan.Xray) != 0 {
		add(s.XrayBridge.BinaryPath, "Xray")
	}
	if len(plan.OMHY) != 0 {
		add(s.OMHYBridge.BinaryPath, "oh-my-hysteria")
	}
	return out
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
