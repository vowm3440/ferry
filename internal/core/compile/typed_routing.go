package compile

import (
	"errors"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
)

func appendRouteRawMessage(data, routeData []byte) []byte {
	data = append(data[:len(data)-1], `,"route":`...)
	data = append(data, routeData...)
	return append(data, '}')
}

func typedRouteRules(source []any) ([]option.Rule, error) {
	rules := make([]option.Rule, len(source))
	for index, item := range source {
		raw, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("compiled route rule has an invalid shape")
		}
		rule, err := typedRouteRule(raw)
		if err != nil {
			return nil, err
		}
		rules[index] = rule
	}
	return rules, nil
}

func typedRouteRule(source map[string]any) (option.Rule, error) {
	typeName := routeString(source["type"])
	action, err := typedRouteAction(source)
	if err != nil {
		return option.Rule{}, err
	}
	if typeName == "logical" {
		return typedLogicalRouteRule(source, action)
	}
	if typeName != "" {
		return option.Rule{}, errors.New("compiled route rule has an unknown type")
	}
	return option.Rule{
		Type: "default",
		DefaultOptions: option.DefaultRule{
			RawDefaultRule: typedRouteConditions(source), RuleAction: action,
		},
	}, nil
}

func typedLogicalRouteRule(source map[string]any, action option.RuleAction) (option.Rule, error) {
	rawRules, ok := source["rules"].([]map[string]any)
	if !ok {
		return option.Rule{}, errors.New("compiled logical route rule has invalid children")
	}
	rules := make([]option.Rule, len(rawRules))
	for index, raw := range rawRules {
		rule, err := typedRouteRule(raw)
		if err != nil {
			return option.Rule{}, err
		}
		rules[index] = rule
	}
	return option.Rule{
		Type: "logical",
		LogicalOptions: option.LogicalRule{
			RawLogicalRule: option.RawLogicalRule{
				Mode: routeString(source["mode"]), Rules: rules, Invert: routeBool(source["invert"]),
			},
			RuleAction: action,
		},
	}, nil
}

func typedRouteConditions(source map[string]any) option.RawDefaultRule {
	return option.RawDefaultRule{
		Inbound: routeStrings(source["inbound"]), IPVersion: routeInt(source["ip_version"]),
		Network: routeStrings(source["network"]), Protocol: routeStrings(source["protocol"]),
		Domain: routeStrings(source["domain"]), DomainSuffix: routeStrings(source["domain_suffix"]),
		DomainKeyword: routeStrings(source["domain_keyword"]), DomainRegex: routeStrings(source["domain_regex"]),
		SourceIPCIDR: routeStrings(source["source_ip_cidr"]), IPCIDR: routeStrings(source["ip_cidr"]),
		SourcePort: routePorts(source["source_port"]), SourcePortRange: routeStrings(source["source_port_range"]),
		Port: routePorts(source["port"]), PortRange: routeStrings(source["port_range"]),
		ProcessName: routeStrings(source["process_name"]), ProcessPath: routeStrings(source["process_path"]),
		ProcessPathRegex: routeStrings(source["process_path_regex"]), PackageName: routeStrings(source["package_name"]),
		PackageNameRegex: routeStrings(source["package_name_regex"]), User: routeStrings(source["user"]),
		ClashMode: routeString(source["clash_mode"]), RuleSet: routeStrings(source["rule_set"]),
		IPIsPrivate: routeBool(source["ip_is_private"]), SourceIPIsPrivate: routeBool(source["source_ip_is_private"]),
		Invert: routeBool(source["invert"]),
	}
}

func typedRouteAction(source map[string]any) (option.RuleAction, error) {
	switch routeString(source["action"]) {
	case "":
		return option.RuleAction{}, nil
	case "route":
		return option.RuleAction{Action: "route", RouteOptions: option.RouteActionOptions{
			Outbound: routeString(source["outbound"]),
			RawRouteOptionsActionOptions: option.RawRouteOptionsActionOptions{
				TLSFragment: routeBool(source["tls_fragment"]), TLSRecordFragment: routeBool(source["tls_record_fragment"]),
			},
		}}, nil
	case "reject":
		return option.RuleAction{Action: "reject", RejectOptions: option.RejectActionOptions{Method: C.RuleActionRejectMethodDefault}}, nil
	case "hijack-dns":
		return option.RuleAction{Action: "hijack-dns"}, nil
	case "sniff":
		return typedSniffAction(source)
	case "resolve":
		return option.RuleAction{Action: "resolve", ResolveOptions: option.RouteActionResolve{
			Server: routeString(source["server"]), Strategy: routeDomainStrategy(routeString(source["strategy"])),
		}}, nil
	default:
		return option.RuleAction{}, errors.New("compiled route rule has an unknown action")
	}
}

func routeDomainStrategy(value string) option.DomainStrategy {
	switch value {
	case "prefer_ipv4":
		return option.DomainStrategy(C.DomainStrategyPreferIPv4)
	case "prefer_ipv6":
		return option.DomainStrategy(C.DomainStrategyPreferIPv6)
	case "ipv4_only":
		return option.DomainStrategy(C.DomainStrategyIPv4Only)
	case "ipv6_only":
		return option.DomainStrategy(C.DomainStrategyIPv6Only)
	default:
		return option.DomainStrategy(C.DomainStrategyAsIS)
	}
}

func typedSniffAction(source map[string]any) (option.RuleAction, error) {
	timeout, err := time.ParseDuration(routeString(source["timeout"]))
	if err != nil {
		return option.RuleAction{}, errors.New("compiled sniff rule has an invalid timeout")
	}
	return option.RuleAction{
		Action: "sniff", SniffOptions: option.RouteActionSniff{Timeout: badoption.Duration(timeout)},
	}, nil
}

func routeStrings(value any) []string {
	if text, ok := value.(string); ok {
		return []string{text}
	}
	result, _ := value.([]string)
	return result
}

func routePorts(value any) []uint16 {
	result, _ := value.([]uint16)
	return result
}

func routeString(value any) string {
	result, _ := value.(string)
	return result
}

func routeBool(value any) bool {
	result, _ := value.(bool)
	return result
}

func routeInt(value any) int {
	result, _ := value.(int)
	return result
}
