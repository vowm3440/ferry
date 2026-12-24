package compile

import (
	"errors"
	"net/netip"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badjson"
	"github.com/sagernet/sing/common/json/badoption"
)

func typedDNSOptions(source map[string]any) (*option.DNSOptions, error) {
	result := &option.DNSOptions{RawDNSOptions: option.RawDNSOptions{
		Final:            routeString(source["final"]),
		DNSClientOptions: option.DNSClientOptions{Strategy: routeDomainStrategy(routeString(source["strategy"])), Optimistic: &option.OptimisticDNSOptions{Enabled: true}},
	}}
	for _, value := range source["servers"].([]any) {
		server, err := typedDNSServer(value.(map[string]any))
		if err != nil {
			return nil, err
		}
		result.Servers = append(result.Servers, server)
	}
	for _, value := range source["rules"].([]any) {
		result.Rules = append(result.Rules, typedDNSRule(value.(map[string]any)))
	}
	return result, nil
}

func typedDNSServer(source map[string]any) (option.DNSServerOptions, error) {
	result := option.DNSServerOptions{Type: routeString(source["type"]), Tag: routeString(source["tag"])}
	dialer := option.DialerOptions{Detour: routeString(source["detour"])}
	if resolver := routeString(source["domain_resolver"]); resolver != "" {
		dialer.DomainResolver = &option.DomainResolveOptions{Server: resolver}
	}
	remote := option.RemoteDNSServerOptions{RawLocalDNSServerOptions: option.RawLocalDNSServerOptions{DialerOptions: dialer}, DNSServerAddressOptions: option.DNSServerAddressOptions{Server: routeString(source["server"]), ServerPort: uint16(routeInt(source["server_port"]))}}
	tls := option.RemoteTLSDNSServerOptions{RemoteDNSServerOptions: remote}
	switch result.Type {
	case "local":
		result.Options = &option.LocalDNSServerOptions{}
	case "udp", "tcp":
		result.Options = &remote
	case "tls", "quic":
		result.Options = &tls
	case "https", "h3":
		result.Options = &option.RemoteHTTPSDNSServerOptions{RemoteTLSDNSServerOptions: tls, Path: routeString(source["path"])}
	case "fakeip":
		result.Options = typedFakeIPServer(source)
	case "hosts":
		result.Options = typedHostsServer(source)
	case "ferry-adblock-dns":
		result.Options = &option.StubOptions{}
	default:
		return result, errors.New("unknown compiled DNS transport")
	}
	return result, nil
}

func typedFakeIPServer(source map[string]any) *option.FakeIPDNSServerOptions {
	result := &option.FakeIPDNSServerOptions{}
	if prefix := routeString(source["inet4_range"]); prefix != "" {
		value := badoption.Prefix(netip.MustParsePrefix(prefix))
		result.Inet4Range = &value
	}
	if prefix := routeString(source["inet6_range"]); prefix != "" {
		value := badoption.Prefix(netip.MustParsePrefix(prefix))
		result.Inet6Range = &value
	}
	return result
}

func typedHostsServer(source map[string]any) *option.HostsDNSServerOptions {
	result := &option.HostsDNSServerOptions{Predefined: new(badjson.TypedMap[string, badoption.Listable[netip.Addr]])}
	for domain, addresses := range source["predefined"].(map[string][]string) {
		values := make(badoption.Listable[netip.Addr], len(addresses))
		for i, address := range addresses {
			values[i] = netip.MustParseAddr(address)
		}
		result.Predefined.Put(domain, values)
	}
	return result
}

func typedDNSRule(source map[string]any) option.DNSRule {
	action := option.DNSRuleAction{Action: routeString(source["action"])}
	if action.Action == "route" {
		action.RouteOptions.Server = routeString(source["server"])
		action.RouteOptions.DisableCache = routeBool(source["disable_cache"])
	}
	if action.Action == "predefined" {
		rcode := option.DNSRCode(dns.RcodeSuccess)
		action.PredefinedOptions.Rcode = &rcode
	}
	if routeString(source["type"]) == "logical" {
		children := source["rules"].([]map[string]any)
		rules := make([]option.DNSRule, len(children))
		for i, child := range children {
			rules[i] = typedDNSRule(child)
		}
		return option.DNSRule{Type: "logical", LogicalOptions: option.LogicalDNSRule{RawLogicalDNSRule: option.RawLogicalDNSRule{Mode: routeString(source["mode"]), Rules: rules, Invert: routeBool(source["invert"])}, DNSRuleAction: action}}
	}
	var queryTypes badoption.Listable[option.DNSQueryType]
	if names := routeStrings(source["query_type"]); names != nil {
		queryTypes = make(badoption.Listable[option.DNSQueryType], len(names))
		for i, name := range names {
			queryTypes[i] = option.DNSQueryType(dns.StringToType[name])
		}
	}
	return option.DNSRule{Type: "default", DefaultOptions: option.DefaultDNSRule{RawDefaultDNSRule: option.RawDefaultDNSRule{
		Inbound: routeStrings(source["inbound"]), QueryType: queryTypes, ClashMode: routeString(source["clash_mode"]),
		Domain: routeStrings(source["domain"]), DomainSuffix: routeStrings(source["domain_suffix"]), DomainRegex: routeStrings(source["domain_regex"]),
		ProcessPathRegex: routeStrings(source["process_path_regex"]), RuleSet: routeStrings(source["rule_set"]), Invert: routeBool(source["invert"]),
		IPCIDR: routeStrings(source["ip_cidr"]), IPIsPrivate: routeBool(source["ip_is_private"]),
	}, DNSRuleAction: action}}
}
