package rulesets

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

func BenchmarkRuleSetValidationAndLoad(b *testing.B) {
	data := benchmarkRuleSetData(b, 512)
	b.Run("validate-full", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := validateSRS(data); err != nil {
				b.Fatal(err)
			}
		}
	})

	root := b.TempDir()
	if err := os.WriteFile(filepath.Join(root, "geosite-cn.srs"), data, 0600); err != nil {
		b.Fatal(err)
	}
	b.Run("load-cold-manager", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for range b.N {
			manager := New(root)
			if _, err := manager.Load("geosite-cn"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("load-reused-manager", func(b *testing.B) {
		manager := New(root)
		if _, err := manager.Load("geosite-cn"); err != nil {
			b.Fatal(err)
		}
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := manager.Load("geosite-cn"); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("load-parallel", func(b *testing.B) {
		manager := New(root)
		if _, err := manager.Load("geosite-cn"); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if _, err := manager.Load("geosite-cn"); err != nil {
					b.Error(err)
					return
				}
			}
		})
	})
}

func benchmarkRuleSetData(b *testing.B, count int) []byte {
	b.Helper()
	rules := option.PlainRuleSet{Rules: make([]option.HeadlessRule, count)}
	for index := range rules.Rules {
		rules.Rules[index] = option.HeadlessRule{
			Type:           C.RuleTypeDefault,
			DefaultOptions: option.DefaultHeadlessRule{Domain: []string{fmt.Sprintf("host-%04d.example", index)}},
		}
	}
	var data bytes.Buffer
	if err := srs.Write(&data, rules, C.RuleSetVersionCurrent); err != nil {
		b.Fatal(err)
	}
	return data.Bytes()
}
