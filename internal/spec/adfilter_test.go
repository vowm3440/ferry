package spec

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestAdFilteringJSONPreservesExplicitEmptyCategories(t *testing.T) {
	s := Default()
	s.AdFiltering = &AdFilteringConfig{Mode: "optimal", Categories: []string{}}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var restored RunSpec
	if err := json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(restored.AdFiltering, s.AdFiltering) {
		t.Fatalf("JSON changed config: %+v", restored.AdFiltering)
	}
}

func TestLegacyAdRuleSetRemainsValid(t *testing.T) {
	s := Default()
	s.RuleSets = []RuleSet{{ID: "ads", Name: "广告与跟踪拦截", URL: "https://raw.githubusercontent.com/MetaCubeX/meta-rules-dat/sing/geo/geosite/category-ads-all.srs"}}
	s.Rules = append(s.Rules[:1], Rule{ID: "user-ads", Name: "Ads", Enabled: true, Hosts: []string{"ruleset:ads"}, Network: "any", Action: "block"}, s.Rules[1])
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if id, ok := s.RuleSetID("ruleset:ads"); !ok || id != "ads" {
		t.Fatal("lost legacy ads reference")
	}
}

func TestAdFilteringDisabledListsDoNotActivateFiltering(t *testing.T) {
	s := Default()
	s.AdFiltering = &AdFilteringConfig{Mode: "basic", Categories: []string{}, CustomLists: []AdFilterList{{ID: "disabled", Enabled: false}}}
	if s.AdFilteringActive() {
		t.Fatal("disabled list activated filtering")
	}
}

func TestAdFilteringEffectiveModeAndCategories(t *testing.T) {
	cases := []struct {
		name string
		cfg  *AdFilteringConfig
		mode string
		cats []string
	}{
		{name: "nil", mode: "off"},
		{name: "basic", cfg: &AdFilteringConfig{Mode: "basic"}, mode: "basic", cats: []string{"ads"}},
		{name: "optimal", cfg: &AdFilteringConfig{Mode: "optimal"}, mode: "optimal", cats: []string{"ads", "privacy", "malware"}},
		{name: "explicit empty", cfg: &AdFilteringConfig{Mode: "complete", Categories: []string{}}, mode: "complete", cats: []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := Default()
			s.AdFiltering = tc.cfg
			if got := s.EffectiveAdMode(); got != tc.mode {
				t.Fatalf("mode = %q, want %q", got, tc.mode)
			}
			got := s.EffectiveAdCategories()
			if len(got) != len(tc.cats) {
				t.Fatalf("categories = %v, want %v", got, tc.cats)
			}
			for i := range got {
				if got[i] != tc.cats[i] {
					t.Fatalf("categories = %v, want %v", got, tc.cats)
				}
			}
		})
	}
}

func TestAdFilteringValidationNormalizesDomainsAndReferences(t *testing.T) {
	s := Default()
	s.AdFiltering = &AdFilteringConfig{
		Mode:               "basic",
		AllowDomains:       []string{" Example.COM. ", "example.com"},
		CustomBlockDomains: []string{"Block.Example.COM."},
		CustomLists:        []AdFilterList{{ID: "my-list", Name: "My list", URL: "https://example.com/list.srs", Enabled: true}},
	}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	s.NormalizeAdFiltering()
	if got := s.AdFiltering.AllowDomains; len(got) != 1 || got[0] != "example.com" {
		t.Fatalf("allow domains = %v", got)
	}
	if got := s.AdFiltering.CustomBlockDomains; len(got) != 1 || got[0] != "block.example.com" {
		t.Fatalf("block domains = %v", got)
	}
	refs := s.ReferencedRuleSets()
	if len(refs) != 2 || refs[0] != "ads" || refs[1] != "my-list" {
		t.Fatalf("references = %v", refs)
	}
}
