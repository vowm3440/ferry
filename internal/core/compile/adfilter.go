package compile

import (
	"slices"
	"strings"

	"ferry/internal/spec"
)

const (
	adBlockDNSTag       = "__dns_adblock"
	adBlockOutbound     = "__adblock_reject"
	adBlockDNSType      = "ferry-adblock-dns"
	adBlockOutboundType = "ferry-adblock-reject"
)

func adFilterOutbounds(s spec.RunSpec) []any {
	if !s.AdFilteringActive() {
		return nil
	}
	return []any{map[string]any{"type": adBlockOutboundType, "tag": adBlockOutbound}}
}

func adFilterDNSServer(s spec.RunSpec) map[string]any {
	if !s.AdFilteringActive() {
		return nil
	}
	return map[string]any{"type": adBlockDNSType, "tag": adBlockDNSTag}
}

func adFilterRouteRule(s spec.RunSpec) map[string]any {
	if !s.AdFilteringActive() {
		return nil
	}
	rule := adFilterMatch(s)
	rule["action"] = "route"
	rule["outbound"] = adBlockOutbound
	return rule
}

// AdFilterRouteRule returns the matcher used by host-side rule simulation.
func AdFilterRouteRule(s spec.RunSpec) map[string]any {
	return adFilterRouteRule(s)
}

func adFilterDNSRule(s spec.RunSpec) map[string]any {
	if !s.AdFilteringActive() {
		return nil
	}
	rule := adFilterMatch(s)
	rule["action"] = "route"
	rule["server"] = adBlockDNSTag
	rule["query_type"] = []string{"A", "AAAA", "HTTPS", "SVCB"}
	rule["disable_cache"] = true
	return rule
}

func adFilterMatch(s spec.RunSpec) map[string]any {
	var conditions []map[string]any
	if sets := adFilterRuleSetIDs(s); len(sets) > 0 {
		conditions = append(conditions, map[string]any{"rule_set": sets})
	}
	if domains := normalizedDomains(s.AdFiltering.CustomBlockDomains); len(domains) > 0 {
		conditions = append(conditions, map[string]any{"domain_suffix": domains})
	}
	var positive map[string]any
	if len(conditions) == 1 {
		positive = conditions[0]
	} else {
		positive = map[string]any{"type": "logical", "mode": "or", "rules": conditions}
	}
	if allow := normalizedDomains(s.AdFiltering.AllowDomains); len(allow) > 0 {
		return map[string]any{"type": "logical", "mode": "and", "rules": []map[string]any{
			positive, map[string]any{"domain_suffix": allow, "invert": true},
		}}
	}
	return positive
}

func adFilterRuleSetIDs(s spec.RunSpec) []string {
	categories := s.EffectiveAdCategories()
	ids := make([]string, 0, len(categories)+len(s.AdFiltering.CustomLists))
	for _, category := range categories {
		if id := spec.AdCategoryRuleSetID(category); id != "" {
			ids = append(ids, id)
		}
	}
	for _, list := range s.AdFiltering.CustomLists {
		if list.Enabled {
			ids = append(ids, list.ID)
		}
	}
	return slices.Compact(ids)
}

func normalizedDomains(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, raw := range values {
		value := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if value != "" && !seen[value] {
			seen[value] = true
			result = append(result, value)
		}
	}
	return result
}
