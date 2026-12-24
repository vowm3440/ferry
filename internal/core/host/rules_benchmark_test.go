package host

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

func BenchmarkTestRuleColdWarm(b *testing.B) {
	for _, count := range []int{100, 1000} {
		config := spec.Default()
		defaults := spec.DefaultRules()
		config.Rules = []spec.Rule{defaults[0]}
		for i := range count {
			config.Rules = append(config.Rules, spec.Rule{ID: fmt.Sprintf("r-%d", i), Name: "Rule", Enabled: true, Network: "any", Action: "block", Hosts: []string{fmt.Sprintf("host-%d.example", i)}})
		}
		config.Rules = append(config.Rules, defaults[1])
		for _, position := range []string{"first", "last", "miss"} {
			hostname := "unmatched.example"
			if position == "first" {
				hostname = "host-0.example"
			}
			if position == "last" {
				hostname = fmt.Sprintf("host-%d.example", count-1)
			}
			input := telemetry.RuleTestRequest{Config: config, Host: hostname, Port: 443, Network: "tcp"}
			for _, cold := range []bool{true, false} {
				b.Run(fmt.Sprintf("rules-%d/%s/cold-%t", count, position, cold), func(b *testing.B) {
					h := New()
					if !cold {
						if _, err := h.TestRule(context.Background(), input); err != nil {
							b.Fatal(err)
						}
					}
					b.ReportAllocs()
					b.ResetTimer()
					for range b.N {
						if cold {
							h = New()
						}
						if _, err := h.TestRule(context.Background(), input); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}

func BenchmarkTestRuleScalesByRuleCount(b *testing.B) {
	for _, count := range []int{100, 1000} {
		b.Run(fmt.Sprintf("rules-%d-last-hit", count), func(b *testing.B) {
			config := spec.Default()
			config.Rules = make([]spec.Rule, count)
			for index := range config.Rules {
				config.Rules[index] = spec.Rule{
					ID: fmt.Sprintf("rule-%d", index), Name: "Rule", Enabled: true,
					Hosts: []string{fmt.Sprintf("host-%d.example", index)}, Network: "any", Action: "direct",
				}
			}
			input := telemetry.RuleTestRequest{
				Config: config, Host: fmt.Sprintf("host-%d.example", count-1), Port: 443, Network: "tcp",
			}
			host := New()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := host.TestRule(context.Background(), input); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTestRuleWithRuleSet(b *testing.B) {
	for _, count := range []int{100, 1000} {
		root := b.TempDir()
		rules := option.PlainRuleSet{Rules: make([]option.HeadlessRule, count)}
		for index := range rules.Rules {
			rules.Rules[index] = option.HeadlessRule{Type: C.RuleTypeDefault, DefaultOptions: option.DefaultHeadlessRule{Domain: []string{fmt.Sprintf("host-%d.example", index)}}}
		}
		var encoded bytes.Buffer
		if err := srs.Write(&encoded, rules, C.RuleSetVersionCurrent); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "geosite-cn.srs"), encoded.Bytes(), 0600); err != nil {
			b.Fatal(err)
		}
		config := spec.Default()
		defaults := spec.DefaultRules()
		config.Rules = []spec.Rule{defaults[0], {ID: "srs", Name: "SRS", Enabled: true, Hosts: []string{"geosite:cn"}, Network: "any", Action: "block"}, defaults[1]}
		for _, position := range []string{"first", "last", "miss"} {
			hostname := "unmatched.example"
			if position == "first" {
				hostname = "host-0.example"
			}
			if position == "last" {
				hostname = fmt.Sprintf("host-%d.example", count-1)
			}
			input := telemetry.RuleTestRequest{Config: config, Host: hostname, Port: 443, Network: "tcp"}
			for _, cold := range []bool{true, false} {
				b.Run(fmt.Sprintf("srs-rules-%d/%s/cold-%t", count, position, cold), func(b *testing.B) {
					h := NewWithRuleSets(root)
					if !cold {
						if _, err := h.TestRule(context.Background(), input); err != nil {
							b.Fatal(err)
						}
					}
					b.ReportAllocs()
					b.ResetTimer()
					for range b.N {
						if cold {
							h = NewWithRuleSets(root)
						}
						if _, err := h.TestRule(context.Background(), input); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}
