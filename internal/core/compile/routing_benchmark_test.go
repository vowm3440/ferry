package compile

import (
	"context"
	"fmt"
	"testing"

	"ferry/internal/spec"
)

func BenchmarkBuildPreparedRules(b *testing.B) {
	for _, count := range []int{100, 1000} {
		b.Run(fmt.Sprintf("rules-%d", count), func(b *testing.B) {
			plan, err := Prepare(benchmarkRuleConfig(count))
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, _, err := plan.Build(context.Background(), nil, BridgePaths{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCompileRules(b *testing.B) {
	for _, count := range []int{100, 1000} {
		b.Run(fmt.Sprintf("rules-%d", count), func(b *testing.B) {
			config := benchmarkRuleConfig(count)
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

func BenchmarkPrepareRules(b *testing.B) {
	for _, count := range []int{100, 1000} {
		b.Run(fmt.Sprintf("rules-%d", count), func(b *testing.B) {
			config := benchmarkRuleConfig(count)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := Prepare(config); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCompileSniffRouting(b *testing.B) {
	config := fixture()
	config.DNS.Mode = "fakeip"
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, _, _, err := compileRouteWithApps(config, nil, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func benchmarkRuleConfig(count int) spec.RunSpec {
	config := fixture()
	config.Rules = make([]spec.Rule, count)
	for index := range config.Rules {
		config.Rules[index] = spec.Rule{
			ID: fmt.Sprintf("rule-%d", index), Name: "Rule", Enabled: true,
			Network: "any", Action: "direct", Hosts: []string{fmt.Sprintf("host-%d.example", index)},
		}
	}
	return config
}
