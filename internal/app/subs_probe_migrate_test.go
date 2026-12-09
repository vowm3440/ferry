package app

import (
	"encoding/json"
	"strings"
	"testing"

	"ferry/internal/spec"
)

func TestLegacyProbeMigrationPreservesReferencesAndManualChoices(t *testing.T) {
	session, _ := configured(t)
	state := session.snapshot()
	state.Version = 1
	state.DeveloperAssets = developerAssets{}
	state.ProbePolicyInit = false
	state.Config.Groups = []spec.Group{
		{ID: "owned", Name: "Imported", Type: "urltest", TestURL: "https://untrusted.invalid/PRIVATE", Members: []string{"test"}, Interval: "2m", Tolerance: 88},
		{ID: "manual", Name: "Manual", Type: "fallback", TestURL: "https://status.example/own", Members: []string{"owned", "test"}},
		{ID: "legacy", Name: "Old local", Type: "urltest", TestURL: "http://127.0.0.1/", Members: []string{"test"}},
	}
	state.Subs = []savedSubscription{{View: Subscription{ID: "sub", NodeCount: 1, GroupCount: 1}, NodeIDs: []string{"test"}, GroupIDs: []string{"owned"}}}
	raw, _ := json.Marshal(state)
	got, err := decodeSession(raw)
	if err != nil {
		t.Fatal(err)
	}
	g := got.Config.Groups
	if g[0].ID != "owned" || g[0].Interval != "2m" || g[0].Tolerance != 88 || g[0].TestURL != "https://www.gstatic.com/generate_204" ||
		g[1].Members[0] != "owned" || g[1].TestURL != "https://status.example/own" || g[2].TestURL != g[0].TestURL {
		t.Fatalf("unexpected legacy group migration: %+v", g)
	}
	if warnings := got.Subs[0].View.Warnings; len(warnings) != 1 || strings.Contains(warnings[0], "PRIVATE") {
		t.Fatal("missing redacted migration warning")
	}
	g[0].TestURL = "https://manual.example/changed"
	session.apply(got)
	raw, _ = json.Marshal(session.snapshot())
	restored, err := decodeSession(raw)
	if err != nil || restored.Config.Groups[0].TestURL != "https://manual.example/changed" {
		t.Fatal("manual edit lost on next load")
	}
}
