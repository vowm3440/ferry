package routing

import (
	"ferry/internal/spec"
	"strconv"
	"strings"
)

// NeedsResolve reports whether the enabled rule requests real IP resolution.
func NeedsResolve(r spec.Rule) bool {
	if !r.Enabled {
		return false
	}
	if r.Action == "direct_fragment" {
		return hasDomainOrRuleSetHost(r.Hosts)
	}
	if !r.ResolveBefore {
		return false
	}
	for _, host := range r.Hosts {
		if len(ipPrefixes(host)) > 0 || strings.HasPrefix(host, "geoip:") {
			return true
		}
	}
	return false
}

// NeedsRejectQUIC reports whether a direct_fragment rule should prepend a UDP 443
// reject rule so browsers drop QUIC (unfragmented UDP SNI) and fall back to TCP TLS.
func NeedsRejectQUIC(r spec.Rule) bool {
	if !r.Enabled || r.Action != "direct_fragment" || r.Network == "tcp" {
		return false
	}
	return portsAllowPort(r.Ports, 443)
}

// BuildRejectQUIC builds the preceding UDP 443 reject rule for direct_fragment.
func BuildRejectQUIC(s spec.RunSpec, r spec.Rule) (map[string]any, error) {
	if !NeedsRejectQUIC(r) {
		return nil, nil
	}
	if err := s.ValidateRule(r); err != nil {
		return nil, err
	}
	apps, err := s.ExpandApps(r.Apps)
	if err != nil {
		return nil, err
	}
	return BuildRejectQUICValidated(s, r, apps), nil
}

// BuildRejectQUICValidated compiles a validated rule using pre-expanded apps.
func BuildRejectQUICValidated(s spec.RunSpec, r spec.Rule, apps []string) map[string]any {
	if !NeedsRejectQUIC(r) {
		return nil
	}
	r.Apps = apps
	r.Network = "udp"
	r.Ports = []string{"443"}
	conditions := otherConditions(r)
	if hosts := hostConditions(s, r.Hosts); len(hosts) > 0 {
		conditions = append(conditions, logical("or", hosts))
	}
	result := logical("and", conditions)
	result["action"] = "reject"
	return result
}

// BuildResolve preserves non-IP preconditions and skips an already matched domain
// alternative. A fixed real DNS server prevents fake-IP DNS rules from resolving
// the domain back to another fake address. Mode overrides precede this rule.
func BuildResolve(s spec.RunSpec, r spec.Rule) (map[string]any, error) {
	if err := s.ValidateRule(r); err != nil {
		return nil, err
	}
	if !NeedsResolve(r) {
		return nil, nil
	}
	apps, err := s.ExpandApps(r.Apps)
	if err != nil {
		return nil, err
	}
	return BuildResolveValidated(s, r, apps), nil
}

// BuildResolveValidated compiles a validated rule using pre-expanded apps.
func BuildResolveValidated(s spec.RunSpec, r spec.Rule, apps []string) map[string]any {
	if !NeedsResolve(r) {
		return nil
	}
	r.Apps = apps
	conditions := otherConditions(r)
	if r.Action == "direct_fragment" {
		if hosts := hostConditions(s, r.Hosts); len(hosts) > 0 {
			conditions = append(conditions, logical("or", hosts))
		}
		result := logical("and", conditions)
		result["action"], result["server"], result["strategy"] = "resolve", "__dns_remote", s.DNS.Strategy
		return result
	}
	domains := []string{}
	for _, host := range r.Hosts {
		if len(ipPrefixes(host)) == 0 && !strings.HasPrefix(host, "geoip:") {
			domains = append(domains, host)
		}
	}
	if len(domains) > 0 {
		notMatched := logical("or", hostConditions(s, domains))
		notMatched["invert"] = true
		conditions = append(conditions, notMatched)
	}
	result := logical("and", conditions)
	result["action"], result["server"], result["strategy"] = "resolve", "__dns_remote", s.DNS.Strategy
	return result
}

func hasDomainOrRuleSetHost(hosts []string) bool {
	for _, h := range hosts {
		if len(ipPrefixes(h)) == 0 && !strings.HasPrefix(strings.ToLower(h), "geoip:") {
			return true
		}
	}
	return false
}

func portsAllowPort(ports []string, target uint16) bool {
	if len(ports) == 0 {
		return true
	}
	for _, item := range ports {
		if start, end, ok := strings.Cut(item, "-"); ok {
			lo, err1 := strconv.ParseUint(start, 10, 16)
			hi, err2 := strconv.ParseUint(end, 10, 16)
			if err1 == nil && err2 == nil && uint64(target) >= lo && uint64(target) <= hi {
				return true
			}
			continue
		}
		if v, err := strconv.ParseUint(item, 10, 16); err == nil && uint16(v) == target {
			return true
		}
	}
	return false
}
