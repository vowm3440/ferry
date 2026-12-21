package spec

import (
	"fmt"
	"testing"
)

func BenchmarkValidateRules(b *testing.B) {
	for _, count := range []int{100, 1000} {
		b.Run(fmt.Sprintf("rules-%d", count), func(b *testing.B) {
			config := validationBenchmarkSpec(count)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if err := config.Validate(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func validationBenchmarkSpec(ruleCount int) RunSpec {
	config := Default()
	nodeCount := min(ruleCount, MaxNodes)
	groupCount := min(ruleCount, MaxGroups)
	appGroupCount := min(ruleCount, MaxAppGroups)
	ruleSetCount := min(ruleCount, MaxCustomRuleSets)
	config.Nodes = make([]Node, nodeCount)
	for index := range config.Nodes {
		config.Nodes[index] = Node{ID: fmt.Sprintf("node-%04d", index), Tag: fmt.Sprintf("Node %04d", index), Outbound: []byte("{\"type\":\"socks\",\"server\":\"127.0.0.1\",\"server_port\":1080}")}
	}
	config.Groups = make([]Group, groupCount)
	for index := range config.Groups {
		config.Groups[index] = Group{ID: fmt.Sprintf("group-%03d", index), Name: fmt.Sprintf("Group %03d", index), Type: "select", Members: []string{config.Nodes[0].ID}}
	}
	config.AppGroups = make([]AppGroup, appGroupCount)
	for index := range config.AppGroups {
		config.AppGroups[index] = AppGroup{ID: fmt.Sprintf("app-%03d", index), Name: fmt.Sprintf("App group %03d", index), Apps: []string{fmt.Sprintf("app-%03d.exe", index)}}
	}
	config.RuleSets = make([]RuleSet, ruleSetCount)
	for index := range config.RuleSets {
		config.RuleSets[index] = RuleSet{ID: fmt.Sprintf("custom-%02d", index), Name: fmt.Sprintf("Custom %02d", index), URL: fmt.Sprintf("https://example.com/%02d.srs", index)}
	}
	config.Rules = make([]Rule, ruleCount)
	for index := range config.Rules {
		target := config.Nodes[nodeCount-1].ID
		if index%2 != 0 {
			target = config.Groups[groupCount-1].ID
		}
		config.Rules[index] = Rule{ID: fmt.Sprintf("rule-%04d", index), Name: "Rule", Enabled: true, Apps: []string{AppGroupPrefix + config.AppGroups[appGroupCount-1].ID}, Hosts: []string{CustomRuleSetPrefix + config.RuleSets[ruleSetCount-1].ID}, Ports: []string{"443"}, Network: "any", Action: "proxy", TargetID: target}
	}
	return config
}
