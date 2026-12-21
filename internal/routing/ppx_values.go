package routing

import "strings"

func ppxValues(value string) []string {
	result := []string{}
	for _, part := range strings.Split(value, ";") {
		part = strings.TrimSpace(part)
		if part == "*" || strings.EqualFold(part, "any") {
			return []string{}
		}
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}
