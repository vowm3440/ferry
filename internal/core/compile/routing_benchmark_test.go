package compile

import (
	"fmt"
	"testing"

	"ferry/internal/spec"
)

func BenchmarkCompileRules(b *testing.B) {
	for _, count := range []int{100, 1000} {
		b.Run(fmt.Sprintf("rules-%d", count), func(b *testing.B) {
			config := fixture()
			config.Rules = make([]spec.Rule, count)
			for index := range config.Rules {
				config.Rules[index] = spec.Rule{ID: fmt.Sprintf("rule-%d", index), Name: "Rule", Enabled: true, Network: "any", Action: "direct", Hosts: []string{fmt.Sprintf("host-%d.example", index)}}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := Compile(config); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
