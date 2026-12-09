package app

import (
	"context"
	"encoding/json"
	"ferry/internal/spec"
	"strings"
	"testing"
)

func TestLegacyPackExportRequiresPrivateURLDecision(t *testing.T) {
	s, _ := emptySession()
	s.config.RuleSets = []spec.RuleSet{{ID: "office", Name: "Office", URL: "https://cdn.example/office.srs?ticket=private-test-marker"}}
	out, err := s.Rules().ExportPack(context.Background(), "Share", "")
	if err == nil || out != "" || strings.Contains(err.Error(), "private-test-marker") {
		t.Fatalf("legacy exporter did not stop safely (err=%v outputBytes=%d)", err, len(out))
	}
}

func TestPackExportChoicesRoundTripAndKeepSource(t *testing.T) {
	s, _ := emptySession()
	ctx := context.Background()
	s.config.RuleSets = []spec.RuleSet{{ID: "office", Name: "Office", URL: "https://cdn.example/a.srs?ticket=test-secret"}}
	s.config.Rules = append(s.config.Rules[:1], spec.Rule{ID: "mixed", Name: "Mixed", Enabled: false, Hosts: []string{"ruleset:office", "example.org"}, Network: "any", Action: "direct"}, s.config.Rules[1])
	s.config.DNS.Rules = []spec.DNSRule{{ID: "split", Name: "Split", Enabled: false, Domains: []string{"example.org", "ruleset:office"}, Server: "remote"}}
	s.config.Groups = []spec.Group{{ID: "dynamic", Name: "Dynamic", Type: "urltest", Members: []string{"__direct"}, MatchRegex: "Office", TestURL: "https://probe.example/p?q=test-secret"}}
	review, e := s.Rules().PreviewPackExport(ctx)
	if e != nil || len(review.RuleSets) != 1 || review.RuleSets[0] != (PackExportSet{ID: "office", RouteRules: 1, DNSRules: 1}) || len(review.ProbeGroups) != 1 {
		t.Fatalf("invalid preview: %+v %v", review, e)
	}
	previewJSON, _ := json.Marshal(review)
	if strings.Contains(string(previewJSON), "test-secret") {
		t.Fatal("private query reached preview")
	}
	for _, replacement := range []string{"", "https://public.example/office.srs"} {
		options := PackExportOptions{Revision: review.Revision, RuleSetURLs: map[string]string{"office": replacement}}
		raw, e := s.Rules().ExportPackWithOptions(ctx, "Share", "", options)
		if e != nil || strings.Contains(raw, "test-secret") {
			t.Fatalf("unsafe export or error: %v", e)
		}
		target, _ := emptySession()
		p, e := target.Rules().PreviewPack(ctx, raw)
		if e != nil {
			t.Fatal(e)
		}
		want := 0
		if replacement != "" {
			want = 1
		}
		if p.PreRuleCount != want || p.DNSRuleCount != want || p.RuleSetCount != want {
			t.Fatalf("dependent rules changed meaning: %+v", p)
		}
		if _, e = target.Rules().ImportPack(ctx, raw, "prepend"); e != nil {
			t.Fatal(e)
		}
		if e = target.config.Validate(); e != nil {
			t.Fatal(e)
		}
		if want == 1 && target.config.RuleSets[0].URL != replacement {
			t.Fatal("lost replacement")
		}
	}
	if !strings.Contains(s.config.RuleSets[0].URL, "test-secret") || len(s.config.DNS.Rules) != 1 {
		t.Fatal("export mutated source")
	}
	for _, opts := range []PackExportOptions{
		{Revision: "expired", RuleSetURLs: map[string]string{"office": ""}},
		{Revision: review.Revision, RuleSetURLs: map[string]string{}},
		{Revision: review.Revision, RuleSetURLs: map[string]string{"other": ""}},
		{Revision: review.Revision, RuleSetURLs: map[string]string{"office": "https://public.example/x.srs?ticket=test-secret"}},
		{Revision: review.Revision, RuleSetURLs: map[string]string{"office": "https://localhost/x.srs"}},
	} {
		raw, e := s.Rules().ExportPackWithOptions(ctx, "", "", opts)
		if e == nil || raw != "" || strings.Contains(e.Error(), "test-secret") {
			t.Fatalf("unsafe decision accepted or exposed: %v", e)
		}
	}
}
