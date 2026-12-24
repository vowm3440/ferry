package routing

import (
	"encoding/json"
	"strings"
	"testing"

	"ferry/internal/spec"
)

func TestBuildCustomRuleSetAndDNSDomains(t *testing.T) {
	s := spec.Default()
	s.RuleSets = []spec.RuleSet{{ID: "openai", Name: "OpenAI", URL: "https://example.com/openai.srs"}}
	r := spec.Rule{ID: "r1", Name: "AI", Enabled: true, Hosts: []string{"ruleset:openai", "*.openai.com"}, Network: "any", Action: "proxy", TargetID: "proxy"}
	built, err := Build(s, r)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(built)
	if !strings.Contains(string(data), `"rule_set":["openai"]`) || !strings.Contains(string(data), `"domain_suffix":[".openai.com"]`) {
		t.Fatalf("unexpected compiled rule: %s", data)
	}
	dnsCond := BuildDNSDomains(s, []string{"*.corp", "geosite:cn", "ruleset:openai"})
	dnsJSON, _ := json.Marshal(dnsCond)
	if !strings.Contains(string(dnsJSON), `"rule_set":["geosite-cn","openai"]`) || !strings.Contains(string(dnsJSON), `".corp"`) {
		t.Fatalf("unexpected DNS matcher: %s", dnsJSON)
	}
}

func TestBuildLazyPresetGeneratesValidCompleteConfig(t *testing.T) {
	base := spec.Default()
	opts := DefaultLazyPresetOptions()
	opts.IntranetDNS = "udp://10.0.0.53"
	next, err := BuildLazyPreset(base, opts)
	if err != nil {
		t.Fatalf("BuildLazyPreset failed: %v", err)
	}
	if len(next.RuleSets) < 5 || len(next.AppGroups) < 3 || len(next.Rules) < 10 {
		t.Fatalf("incomplete preset: sets=%d groups=%d rules=%d", len(next.RuleSets), len(next.AppGroups), len(next.Rules))
	}
	if len(next.DNS.Servers) != 1 || next.DNS.Servers[0].ID != "corp-intranet" || len(next.DNS.Rules) != 2 {
		t.Fatalf("unexpected split DNS: %+v", next.DNS)
	}
	if next.Rules[0].ID != spec.BuiltinLANRuleID || next.Rules[len(next.Rules)-1].ID != spec.BuiltinDefaultRuleID {
		t.Fatal("preset violated pinned rule order")
	}
}

func TestBuildLazyPresetMergePreservesUserRules(t *testing.T) {
	base := spec.Default()
	base.Rules = append(spec.DefaultRules()[:1],
		spec.Rule{ID: "user-custom", Name: "My Rule", Enabled: true, Hosts: []string{"my.example.com"}, Network: "any", Action: "direct"},
		spec.DefaultRules()[1],
	)
	opts := DefaultLazyPresetOptions()
	opts.ReplaceExisting = false
	next, err := BuildLazyPreset(base, opts)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range next.Rules {
		if r.ID == "user-custom" {
			found = true
		}
	}
	if !found {
		t.Fatal("merge mode dropped existing user rule")
	}
}

func TestLazyPresetMigratesOnlyUnmodifiedLegacyAdRule(t *testing.T) {
	for _, legacy := range []spec.Rule{
		{ID: "preset-ads-block", Name: "广告与跟踪拦截", Enabled: true, Apps: []string{}, Hosts: []string{"ruleset:ads"}, Ports: []string{}, Network: "any", Action: "block"},
		{ID: "preset-ads-block", Name: "改过的广告规则", Enabled: true, Apps: []string{}, Hosts: []string{"ruleset:ads", "custom.example"}, Ports: []string{}, Network: "any", Action: "block"},
	} {
		base := spec.Default()
		base.AdFiltering = &spec.AdFilteringConfig{Mode: "basic", AllowDomains: []string{"safe.example"}, CustomBlockDomains: []string{"custom.example"}, CustomLists: []spec.AdFilterList{{ID: "my-filter", Name: "Mine", URL: "https://example.com/filter.srs", Enabled: true}}}
		base.Rules = append(spec.DefaultRules()[:1], legacy, spec.DefaultRules()[1])
		next, err := BuildLazyPreset(base, DefaultLazyPresetOptions())
		if err != nil {
			t.Fatal(err)
		}
		if next.AdFiltering == nil || next.AdFiltering.Mode != "optimal" || next.AdFiltering.AllowDomains[0] != "safe.example" || next.AdFiltering.CustomLists[0].ID != "my-filter" {
			t.Fatalf("ad filter migration lost saved settings: %+v", next.AdFiltering)
		}
		count := 0
		for _, rule := range next.Rules {
			if rule.ID == "preset-ads-block" {
				count++
			}
		}
		want := 0
		if legacy.Name != "广告与跟踪拦截" {
			want = 1
		}
		if count != want {
			t.Fatalf("legacy rule %q count = %d, want %d", legacy.Name, count, want)
		}
	}
}

func TestV070LazyPresetAIGroupAndExpandedAIRuleSets(t *testing.T) {
	base := spec.Default()
	opts := DefaultLazyPresetOptions()
	opts.CreateAIGroup = true
	next, err := BuildLazyPreset(base, opts)
	if err != nil {
		t.Fatalf("BuildLazyPreset(CreateAIGroup=true) failed: %v", err)
	}
	if len(next.Groups) != 1 || next.Groups[0].ID != "g-ai-fixed" || !next.Groups[0].StickyFallback {
		t.Fatalf("expected AI fixed sticky fallback group, got %+v", next.Groups)
	}
	if len(next.DNS.FakeIPFilter) == 0 {
		t.Fatal("expected default FakeIPFilter populated by lazy preset")
	}
	hasGemini := false
	for _, rs := range next.RuleSets {
		if rs.ID == "gemini" {
			hasGemini = true
		}
	}
	if !hasGemini {
		t.Fatalf("expected gemini SRS in AI preset, got %+v", next.RuleSets)
	}
}
