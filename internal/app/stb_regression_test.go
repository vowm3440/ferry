package app

import (
	"context"
	"strings"
	"testing"

	"ferry/internal/netmon"
	"ferry/internal/release"
	"ferry/internal/spec"
)

func TestResolveManifestURLUsesRollingBetaTag(t *testing.T) {
	feed, err := release.RequireUpdateFeed()
	if err != nil {
		t.Fatal(err)
	}
	src := UpdateSource{ManifestURL: feed.ManifestURL, BetaManifestURL: feed.BetaManifestURL}
	if got := resolveManifestURL(src, "beta"); !strings.Contains(got, "/releases/download/manifest-beta/manifest-beta.json") {
		t.Fatalf("unexpected beta manifest URL: %s", got)
	}
	if got := resolveManifestURL(src, "stable"); !strings.Contains(got, "/releases/latest/download/manifest-stable.json") {
		t.Fatalf("unexpected stable manifest URL: %s", got)
	}
}

func TestSceneEvaluatePersistsPrimaryOutboundWhenCoreStopped(t *testing.T) {
	s := NewSession(&remoteFixture{})
	s.config.Nodes = []spec.Node{{ID: "n1", Tag: "JP"}, {ID: "n2", Tag: "SG"}}
	s.settings.AutoSceneEnabled = true
	s.settings.Scenes = []NetworkScene{{
		ID:              "office",
		Name:            "Office",
		Enabled:         true,
		SSIDs:           []string{"Corp-WiFi"},
		PrimaryOutbound: "n2",
	}}
	fp := netmon.NetworkFingerprint{SSID: "Corp-WiFi", Hash: "abc"}
	if _, err := s.EvaluateScene(context.Background(), fp, true); err != nil {
		t.Fatal(err)
	}
	if got := s.selected["proxy"]; got != "n2" {
		t.Fatalf("expected PrimaryOutbound n2 persisted while stopped, got %q", got)
	}
}

func TestSettingsSetInvokesHooksOutsideSessionLock(t *testing.T) {
	s := NewSession(&remoteFixture{})
	hookRan := false
	s.SetLightweightHook(func(bool) error {
		// Acquiring s.mu inside the hook would deadlock if Settings.Set held s.mu.
		s.mu.Lock()
		hookRan = true
		s.mu.Unlock()
		return nil
	})
	cfg, err := (&Settings{s}).Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Lightweight = !cfg.Lightweight
	if err := (&Settings{s}).Set(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if !hookRan {
		t.Fatal("expected lightweight hook to run")
	}
}
