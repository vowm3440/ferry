// Package routing builds portable rule JSON without linking the core into the GUI.
package routing

import (
	"ferry/internal/spec"
	"strconv"
	"strings"
)

// Build validates and compiles one rule. The caller controls enabled/order semantics.
func Build(s spec.RunSpec, r spec.Rule) (map[string]any, error) {
	if err := s.ValidateRule(r); err != nil {
		return nil, err
	}
	apps, err := s.ExpandApps(r.Apps)
	if err != nil {
		return nil, err
	}
	return BuildValidated(s, r, apps), nil
}

// BuildValidated compiles a rule already covered by RunSpec.Validate.
func BuildValidated(s spec.RunSpec, r spec.Rule, apps []string) map[string]any {
	r.Apps = apps
	conditions := otherConditions(r)
	if hosts := hostConditions(s, r.Hosts); len(hosts) > 0 {
		conditions = append(conditions, logical("or", hosts))
	}
	result := logical("and", conditions)
	result["action"] = "route"
	switch r.Action {
	case "block":
		result["action"] = "reject"
	case "direct":
		result["outbound"] = "__direct"
	case "direct_fragment":
		result["outbound"] = "__direct"
		result["tls_fragment"] = true
		result["tls_record_fragment"] = true
	case "proxy":
		result["outbound"] = OutboundTag(s, r.TargetID)
		if r.ID == spec.BuiltinDefaultRuleID {
			result["outbound"] = OutboundTag(s, "")
		}
	}
	return result
}

// OutboundTag maps empty/default proxy targets to the actual selector tag.
// Existing groups named "proxy" remain explicitly addressable by their ID.
// Explicit targets must have passed RunSpec.ValidateRule first.
func OutboundTag(s spec.RunSpec, target string) string {
	if target == "proxy" {
		for _, group := range s.Groups {
			if group.ID == target {
				return target
			}
		}
	}
	if target != "" && target != "proxy" {
		return target
	}
	if len(s.Groups) > 0 {
		return s.Groups[0].ID
	}
	return "proxy"
}

func otherConditions(r spec.Rule) []map[string]any {
	conditions := make([]map[string]any, 0, 4)
	if len(r.Apps) > 0 {
		conditions = append(conditions, map[string]any{"process_path_regex": processPatterns(r.Apps)})
	}
	if r.Network != "any" {
		conditions = append(conditions, map[string]any{"network": []string{r.Network}})
	}
	if len(r.Ports) > 0 {
		ports, ranges := []uint16{}, []string{}
		seenPorts, seenRanges := map[uint16]struct{}{}, map[string]struct{}{}
		for _, port := range r.Ports {
			if strings.Contains(port, "-") {
				rangeValue := strings.ReplaceAll(port, "-", ":")
				if _, ok := seenRanges[rangeValue]; !ok {
					seenRanges[rangeValue] = struct{}{}
					ranges = append(ranges, rangeValue)
				}
				continue
			}
			value, _ := strconv.ParseUint(port, 10, 16)
			portValue := uint16(value)
			if _, ok := seenPorts[portValue]; !ok {
				seenPorts[portValue] = struct{}{}
				ports = append(ports, portValue)
			}
		}
		fields := []map[string]any{}
		if len(ports) > 0 {
			fields = append(fields, map[string]any{"port": ports})
		}
		if len(ranges) > 0 {
			fields = append(fields, map[string]any{"port_range": ranges})
		}
		conditions = append(conditions, logical("or", fields))
	}
	return conditions
}

// DirectProcessRegexes returns process_path_regex patterns for enabled pure
// direct-by-app rules so DNS compilation can bypass FakeIP for those processes.
func DirectProcessRegexes(s spec.RunSpec) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range s.Rules {
		if !r.Enabled || r.Action != "direct" || len(r.Apps) == 0 || len(r.Hosts) > 0 || len(r.Ports) > 0 {
			continue
		}
		if r.Network != "" && r.Network != "any" {
			continue
		}
		apps, err := s.ExpandApps(r.Apps)
		if err != nil {
			continue
		}
		for _, pattern := range processPatterns(apps) {
			if !seen[pattern] {
				seen[pattern] = true
				out = append(out, pattern)
			}
		}
	}
	return out
}

func processPatterns(apps []string) []string {
	basenameExpressions := make([]string, 0, len(apps))
	basenameSeen := make(map[string]struct{}, len(apps))
	pathPatterns := make([]string, 0, len(apps))
	pathSeen := make(map[string]struct{}, len(apps))
	for _, app := range apps {
		normalized := strings.ReplaceAll(app, "/", `\`)
		if !strings.Contains(normalized, `\`) {
			basenameExpressions = appendUnique(basenameExpressions, basenameSeen, globPattern(normalized))
			continue
		}
		pattern := processPattern(normalized)
		pathPatterns = appendUnique(pathPatterns, pathSeen, pattern)
	}
	if len(basenameExpressions) == 0 {
		return pathPatterns
	}
	merged := "(?i)(?:^|\\\\)(?:" + strings.Join(basenameExpressions, "|") + ")$"
	return append([]string{merged}, pathPatterns...)
}

func logical(mode string, rules []map[string]any) map[string]any {
	if len(rules) == 0 {
		return map[string]any{}
	}
	if len(rules) == 1 {
		return rules[0]
	}
	return map[string]any{"type": "logical", "mode": mode, "rules": rules}
}
