package compile

import (
	"ferry/internal/routing"
	"ferry/internal/spec"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

func compileDNS(s spec.RunSpec, nodes []spec.ParsedNode) map[string]any {
	servers, rules := initialDNSConfig(s, nodes)
	if server := adFilterDNSServer(s); server != nil {
		servers = append(servers, server)
	}
	inbounds, qtypes := fakeIPTargets(s)
	rules = append(rules, map[string]any{"clash_mode": "direct", "action": "route", "server": "__dns_direct"})
	if rule := adFilterDNSRule(s); rule != nil {
		rules = append(rules, rule)
	}
	rules = appendModeDNSRules(s, rules, inbounds, qtypes)
	if procs := routing.DirectProcessRegexes(s); len(procs) > 0 {
		rules = append(rules, map[string]any{"process_path_regex": procs, "action": "route", "server": "__dns_direct"})
	}
	for _, rule := range s.DNS.Rules {
		if rule.Enabled {
			rules = append(rules, compileDNSRule(s, rule))
		}
	}
	dhcpServers, dhcpRules := compileDHCPIntranetDNS(s.DNS)
	servers = append(servers, dhcpServers...)
	rules = append(rules, dhcpRules...)
	if s.DNS.Mode == "fakeip" {
		if len(s.DNS.FakeIPFilter) > 0 {
			bypass := routing.BuildDNSDomains(s, s.DNS.FakeIPFilter)
			bypass["action"], bypass["server"] = "route", "__dns_direct"
			rules = append(rules, bypass)
		}
		servers = append(servers, compileFakeIPServer(s.DNS.Strategy))
		rules = append(rules, map[string]any{"inbound": inbounds, "query_type": qtypes, "action": "route", "server": "__dns_fakeip"}, fakeIPServiceBindingRule(inbounds))
	} else if s.Inbound.Tun.Enabled && s.DNS.Strategy == "ipv4_only" {
		rules = append(rules, fakeIPServiceBindingRule([]string{"__tun"}))
	}
	return map[string]any{"servers": servers, "rules": rules, "final": "__dns_remote", "strategy": s.DNS.Strategy, "optimistic": true}
}

func appendModeDNSRules(s spec.RunSpec, rules []any, inbounds, qtypes []string) []any {
	if s.DNS.Mode == "fakeip" {
		return append(rules,
			map[string]any{"clash_mode": "global", "inbound": inbounds, "query_type": qtypes, "action": "route", "server": "__dns_fakeip"},
			map[string]any{"clash_mode": "global", "inbound": inbounds, "query_type": []string{"HTTPS", "SVCB"}, "action": "predefined", "rcode": "NOERROR"},
			map[string]any{"clash_mode": "global", "action": "route", "server": "__dns_remote"},
		)
	} else {
		return append(rules, map[string]any{"clash_mode": "global", "action": "route", "server": "__dns_remote"})
	}
}

func initialDNSConfig(s spec.RunSpec, nodes []spec.ParsedNode) ([]any, []any) {
	servers := compileDNSServers(s)
	rules := []any{}
	if hostsSrv, hostsRule := compileDNSHosts(s.DNS.Hosts); hostsSrv != nil {
		servers = append(servers, hostsSrv)
		rules = append(rules, hostsRule)
	}
	// Windows DNS Client may resolve a lazy bridge's server on its behalf.
	// Resolve only those exact names before global mode or FakeIP can loop.
	if domains := bridgeServers(s, nodes); len(domains) > 0 {
		rules = append(rules, map[string]any{"inbound": []string{"__tun"}, "query_type": []string{"A", "AAAA"}, "domain": domains, "action": "route", "server": "__dns_direct"})
	}
	return servers, rules
}

func bridgeServers(s spec.RunSpec, nodes []spec.ParsedNode) []string {
	if !s.Inbound.Tun.Enabled || (!s.OMHYBridge.Enabled && !s.XrayBridge.Enabled) {
		return nil
	}
	var domains []string
	seen := map[string]bool{}
	for _, node := range nodes {
		if !(s.OMHYBridge.Enabled && node.Bridge == "omhy") && !(s.XrayBridge.Enabled && node.Bridge == "xray") {
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(node.Fields["server"].(string), "."))
		if _, err := netip.ParseAddr(host); err != nil && !seen[host] {
			domains = append(domains, host)
			seen[host] = true
		}
	}
	return domains
}

func fakeIPServiceBindingRule(inbounds []string) map[string]any {
	return map[string]any{"inbound": inbounds, "query_type": []string{"HTTPS", "SVCB"}, "action": "predefined", "rcode": "NOERROR"}
}

func compileDNSServers(s spec.RunSpec) []any {
	directSrv, directNeeds := dnsServer(s.DNS.Direct, "__dns_direct", "__direct", "__dns_bootstrap")
	bootstrapTag := "__dns_bootstrap"
	if !directNeeds && s.DNS.Direct != "local" {
		bootstrapTag = "__dns_direct"
	}
	remoteSrv, remoteNeeds := dnsServer(s.DNS.Remote, "__dns_remote", DefaultProxy(s), bootstrapTag)
	needsBootstrap := directNeeds || (bootstrapTag == "__dns_bootstrap" && remoteNeeds)
	servers := []any{remoteSrv, directSrv}
	for _, srv := range s.DNS.Servers {
		detour := "__direct"
		if srv.Detour == "proxy" {
			detour = DefaultProxy(s)
		}
		compiledSrv, srvNeeds := dnsServer(srv.Address, customDNSTag(srv.ID), detour, bootstrapTag)
		if srvNeeds && bootstrapTag == "__dns_bootstrap" {
			needsBootstrap = true
		}
		servers = append(servers, compiledSrv)
	}
	if needsBootstrap {
		servers = append(servers, map[string]any{"type": "https", "tag": "__dns_bootstrap", "server": "223.5.5.5", "path": "/dns-query"})
	}
	return servers
}

func compileDNSHosts(entries []spec.HostEntry) (map[string]any, map[string]any) {
	if len(entries) == 0 {
		return nil, nil
	}
	predefined := make(map[string][]string, len(entries))
	domains := make([]string, 0, len(entries))
	for _, e := range entries {
		domain := strings.ToLower(strings.TrimSpace(e.Domain))
		ips := make([]string, 0, len(e.IPs))
		for _, ip := range e.IPs {
			ips = append(ips, strings.TrimSpace(ip))
		}
		predefined[domain] = ips
		domains = append(domains, domain)
	}
	srv := map[string]any{"type": "hosts", "tag": "__dns_hosts", "predefined": predefined}
	rule := map[string]any{"domain": domains, "action": "route", "server": "__dns_hosts"}
	return srv, rule
}

func fakeIPTargets(s spec.RunSpec) ([]string, []string) {
	qtypes := []string{"A"}
	if s.DNS.Strategy != "ipv4_only" {
		qtypes = append(qtypes, "AAAA")
	}
	inbounds := []string{"__mixed"}
	for _, b := range s.Inbound.ExtraInbounds {
		if b.Enabled {
			inbounds = append(inbounds, ExtraInboundTag(b.ID))
		}
	}
	if s.Inbound.Tun.Enabled {
		inbounds = append(inbounds, "__tun")
	}
	return inbounds, qtypes
}

func compileFakeIPServer(strategy string) map[string]any {
	fakeip := map[string]any{"type": "fakeip", "tag": "__dns_fakeip", "inet4_range": "198.18.0.0/15"}
	if strategy != "ipv4_only" {
		fakeip["inet6_range"] = "fc00::/18"
	}
	return fakeip
}

func customDNSTag(id string) string { return "__dns_custom_" + id }

func compileDHCPIntranetDNS(cfg spec.DNS) ([]any, []any) {
	if !cfg.AutoDHCPDNS || len(cfg.DHCPIntranet) == 0 {
		return nil, nil
	}
	servers := make([]any, 0, len(cfg.DHCPIntranet))
	rules := make([]any, 0, len(cfg.DHCPIntranet))
	for i, entry := range cfg.DHCPIntranet {
		tag := "__dns_dhcp_" + strconv.Itoa(i)
		servers = append(servers, map[string]any{
			"type":        "udp",
			"tag":         tag,
			"server":      strings.TrimSpace(entry.ServerIP),
			"server_port": 53,
		})
		suffixes := make([]string, 0, len(entry.Suffixes))
		for _, raw := range entry.Suffixes {
			if s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "."); s != "" {
				suffixes = append(suffixes, s)
			}
		}
		if len(suffixes) > 0 {
			rules = append(rules, map[string]any{
				"domain_suffix": suffixes,
				"action":        "route",
				"server":        tag,
			})
		}
	}
	return servers, rules
}

func compileDNSRule(s spec.RunSpec, rule spec.DNSRule) map[string]any {
	compiled := routing.BuildDNSDomains(s, rule.Domains)
	compiled["action"] = "route"
	switch rule.Server {
	case "direct":
		compiled["server"] = "__dns_direct"
	case "remote":
		compiled["server"] = "__dns_remote"
	default:
		compiled["server"] = customDNSTag(rule.Server)
	}
	return compiled
}

// dnsServer compiles a validated DNS URL or "local" into a sing-box DNS server object.
// It also reports whether the server uses a domain hostname requiring a domain_resolver.
func dnsServer(address, tag, detour, bootstrapTag string) (map[string]any, bool) {
	if address == "local" {
		return map[string]any{"type": "local", "tag": tag}, false
	}
	u, _ := url.Parse(address)
	host := u.Hostname()
	result := map[string]any{"type": u.Scheme, "tag": tag, "server": host}
	if detour != "__direct" {
		result["detour"] = detour
	}
	if u.Port() != "" {
		port, _ := strconv.Atoi(u.Port())
		result["server_port"] = port
	}
	if u.Scheme == "https" || u.Scheme == "h3" {
		path := u.EscapedPath()
		if path == "" {
			path = "/dns-query"
		}
		result["path"] = path
	}
	_, err := netip.ParseAddr(host)
	needsBootstrap := err != nil
	if needsBootstrap {
		result["domain_resolver"] = bootstrapTag
	}
	return result, needsBootstrap
}
