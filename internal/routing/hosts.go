package routing

import (
	"ferry/internal/spec"
	"net/netip"
	"strings"
)

// BuildDNSDomains builds a single DNS matcher map (with OR semantics when multiple condition types exist).
func BuildDNSDomains(s spec.RunSpec, domains []string) map[string]any {
	return logical("or", hostConditions(s, domains))
}

func hostConditions(s spec.RunSpec, hosts []string) []map[string]any {
	var domains, suffixes, expressions, prefixes, sets []string
	domainSeen, suffixSeen := map[string]struct{}{}, map[string]struct{}{}
	expressionSeen, prefixSeen, setSeen := map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}
	for _, host := range hosts {
		if id, ok := s.RuleSetID(host); ok {
			sets = appendUnique(sets, setSeen, id)
			continue
		}
		if values := ipPrefixes(host); len(values) > 0 {
			for _, value := range values {
				prefixes = appendUnique(prefixes, prefixSeen, value)
			}
			continue
		}
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		switch {
		case strings.HasPrefix(host, "*.") && !strings.ContainsAny(host[2:], "*?"):
			suffixes = appendUnique(suffixes, suffixSeen, host[1:])
		case strings.ContainsAny(host, "*?"):
			expressions = appendUnique(expressions, expressionSeen, "^"+globPattern(host)+"$")
		default:
			domains = appendUnique(domains, domainSeen, host)
		}
	}
	result := make([]map[string]any, 0, 4)
	if len(sets) > 0 {
		result = append(result, map[string]any{"rule_set": sets})
	}
	if len(domains) > 0 {
		result = append(result, map[string]any{"domain": domains})
	}
	if len(suffixes) > 0 {
		result = append(result, map[string]any{"domain_suffix": suffixes})
	}
	if len(expressions) > 0 {
		result = append(result, map[string]any{"domain_regex": expressions})
	}
	if len(prefixes) > 0 {
		result = append(result, map[string]any{"ip_cidr": prefixes})
	}
	return result
}

func appendUnique(values []string, seen map[string]struct{}, value string) []string {
	if _, ok := seen[value]; ok {
		return values
	}
	seen[value] = struct{}{}
	return append(values, value)
}

func processPattern(app string) string {
	app = strings.ReplaceAll(app, "/", `\`)
	if strings.HasSuffix(app, `\`) {
		app += "*"
	}
	start := "(?i)^"
	if !strings.Contains(app, `\`) {
		start = `(?i)(?:^|\\)`
	}
	return start + globPattern(app) + "$"
}

func globPattern(value string) string {
	var result strings.Builder
	result.Grow(len(value) * 2)
	for index := 0; index < len(value); index++ {
		c := value[index]
		switch c {
		case '*':
			result.WriteString(".*")
		case '?':
			result.WriteByte('.')
		default:
			if regexMeta(c) {
				result.WriteByte(92)
			}
			result.WriteByte(c)
		}
	}
	return result.String()
}

func regexMeta(value byte) bool {
	switch value {
	case 92, '.', '+', '(', ')', '|', '[', ']', '{', '}', '^', '$':
		return true
	default:
		return false
	}
}

func ipPrefixes(value string) []string {
	if address, err := netip.ParseAddr(value); err == nil {
		return []string{netip.PrefixFrom(address, address.BitLen()).String()}
	}
	if prefix, err := netip.ParsePrefix(value); err == nil {
		return []string{prefix.Masked().String()}
	}
	start, end, found := strings.Cut(value, "-")
	if !found {
		return nil
	}
	first, errFirst := netip.ParseAddr(start)
	last, errLast := netip.ParseAddr(end)
	if errFirst != nil || errLast != nil || first.BitLen() != last.BitLen() || first.Compare(last) > 0 {
		return nil
	}
	return rangePrefixes(first, last)
}

// EstimateExpandedHostMatcherBytes conservatively accounts for CIDR output
// generated from address ranges before several compiled templates retain it.
func EstimateExpandedHostMatcherBytes(hosts []string) int {
	var size int
	for _, host := range hosts {
		start, _, found := strings.Cut(host, "-")
		if !found || (!strings.Contains(start, ":") && !ipv4LiteralCandidate(start)) {
			continue
		}
		for _, prefix := range ipPrefixes(host) {
			size += 2*len(prefix) + 32
		}
	}
	return size
}

func ipv4LiteralCandidate(value string) bool {
	for i := 0; i < len(value); i++ {
		if (value[i] < '0' || value[i] > '9') && value[i] != '.' {
			return false
		}
	}
	return len(value) > 0
}

func rangePrefixes(first, last netip.Addr) []string {
	result := []string{}
	for first.IsValid() && first.Compare(last) <= 0 {
		prefix := netip.PrefixFrom(first, first.BitLen())
		for bits := first.BitLen() - 1; bits >= 0; bits-- {
			candidate := netip.PrefixFrom(first, bits).Masked()
			if candidate.Addr() != first || prefixEnd(candidate).Compare(last) > 0 {
				break
			}
			prefix = candidate
		}
		result = append(result, prefix.String())
		first = prefixEnd(prefix).Next()
	}
	return result
}

func prefixEnd(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Addr().As16()
	start := prefix.Bits()
	if prefix.Addr().Is4() {
		start += 96
	}
	for bit := start; bit < 128; bit++ {
		bytes[bit/8] |= 1 << (7 - bit%8)
	}
	result := netip.AddrFrom16(bytes)
	if prefix.Addr().Is4() {
		return result.Unmap()
	}
	return result
}
