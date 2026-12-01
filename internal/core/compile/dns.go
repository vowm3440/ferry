package compile

import (
	"ferry/internal/routing"
	"ferry/internal/spec"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

func compileDNS(s spec.RunSpec) map[string]any {
	servers := compileDNSServers(s)
	inbounds, qtypes := fakeIPTargets(s)
	rules := []any{}
	if hostsSrv, hostsRule := compileDNSHosts(s.DNS.Hosts); hostsSrv != nil {
		servers = append(servers, hostsSrv)
		rules = append(rules, hostsRule)
	}
	rules = append(rules, map[string]any{"clash_mode": "direct", "action": "route", "server": "__dns_direct"})
	if s.DNS.Mode == "fakeip" {
		rules = append(rules,
			map[string]any{"clash_mode": "global", "inbound": inbounds, "query_type": qtypes, "action": "route", "server": "__dns_fakeip"},
			map[string]any{"clash_mode": "global", "action": "route", "server": "__dns_remote"},
		)
	} else {
		rules = append(rules, map[string]any{"clash_mode": "global", "action": "route", "server": "__dns_remote"})
	}
	if procs := routing.DirectProcessRegexes(s); len(procs) > 0 {
		rules = append(rules, map[string]any{"process_path_regex": procs, "action": "route", "server": "__dns_direct"})
	}
	for _, rule := range s.DNS.Rules {
		if rule.Enabled {
			rules = append(rules, compileDNSRule(s, rule))
		}
	}
	if s.DNS.Mode == "fakeip" {
		servers = append(servers, compileFakeIPServer(s.DNS.Strategy))
		rules = append(rules, map[string]any{"inbound": inbounds, "query_type": qtypes, "action": "route", "server": "__dns_fakeip"})
	}
	return map[string]any{
		"servers":           servers,
		"rules":             rules,
		"final":             "__dns_remote",
		"strategy":          s.DNS.Strategy,
		"independent_cache": true,
	}
}

func compileDNSServers(s spec.RunSpec) []any {
	remoteSrv, remoteNeeds := dnsServer(s.DNS.Remote, "__dns_remote", defaultProxy(s))
	directSrv, directNeeds := dnsServer(s.DNS.Direct, "__dns_direct", "__direct")
	needsBootstrap := remoteNeeds || directNeeds
	servers := []any{remoteSrv, directSrv}
	for _, srv := range s.DNS.Servers {
		detour := "__direct"
		if srv.Detour == "proxy" {
			detour = defaultProxy(s)
		}
		compiledSrv, srvNeeds := dnsServer(srv.Address, customDNSTag(srv.ID), detour)
		if srvNeeds {
			needsBootstrap = true
		}
		servers = append(servers, compiledSrv)
	}
	if needsBootstrap {
		servers = append(servers, map[string]any{"type": "udp", "tag": "__dns_bootstrap", "server": "223.5.5.5"})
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
// It also reports whether the server uses a domain hostname requiring __dns_bootstrap.
func dnsServer(address, tag, detour string) (map[string]any, bool) {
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
		result["domain_resolver"] = "__dns_bootstrap"
	}
	return result, needsBootstrap
}
