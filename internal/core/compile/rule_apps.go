package compile

import "ferry/internal/spec"

func copyExpandedRuleApps(config spec.RunSpec, validated *spec.ValidatedSpec) map[string][]string {
	result := make(map[string][]string, len(config.Rules))
	for _, rule := range config.Rules {
		result[rule.ID] = validated.ExpandedRuleApps(rule.ID)
	}
	return result
}
