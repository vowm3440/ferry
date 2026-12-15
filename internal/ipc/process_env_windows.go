//go:build windows

package ipc

import "strings"

func processEnvironment(environment []string, configDir string) []string {
	result := make([]string, 0, len(environment)+1)
	for _, value := range environment {
		key, _, ok := strings.Cut(value, "=")
		if ok && strings.EqualFold(key, "FERRY_CONFIG_DIR") {
			continue
		}
		result = append(result, value)
	}
	return append(result, "FERRY_CONFIG_DIR="+configDir)
}
