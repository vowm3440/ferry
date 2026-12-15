package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/release"
	"ferry/internal/spec"
)

type liveEditRemote struct {
	sceneTestRemote
	stops, writes int
}

func TestSessionPrefersReportedCoreVersion(t *testing.T) {
	s, r := configured(t)
	if got := s.state(t.Context()).CoreVersion; got != release.CoreVersionFallback {
		t.Fatalf("missing version fallback: %q", got)
	}
	r.state.CoreVersion = "1.2.3"
	if got := s.state(t.Context()).CoreVersion; got != r.state.CoreVersion {
		t.Fatalf("reported core version overwritten: %q", got)
	}
}

func TestExplicitApplyReloadsReferencedRuleSetsEvenWithSameOrder(t *testing.T) {
	s, r := configured(t)
	rule := newRule("geo")
	rule.Hosts = []string{"geosite:cn"}
	saved, err := s.Rules().Save(t.Context(), rule)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.startConfig(t.Context(), s.config); err != nil {
		t.Fatal(err)
	}
	ids := []string{"builtin-lan", saved.ID, "builtin-default"}
	if err := s.Rules().Reorder(t.Context(), ids); err != nil || r.starts != 1 {
		t.Fatalf("same order caused a restart: %v", err)
	}
	if err := s.Rules().Apply(t.Context(), ids); err != nil || r.starts != 2 {
		t.Fatalf("explicit apply did not reload inline sets: starts=%d err=%v", r.starts, err)
	}
}

func TestReconfigureChecksLiveSpecAndMode(t *testing.T) {
	for _, field := range []string{"same", "mode", "node", "DHCP", "log changed", "log synced"} {
		t.Run(field, func(t *testing.T) {
			s, r := configured(t)
			if err := s.startConfig(t.Context(), s.config); err != nil {
				t.Fatal(err)
			}
			live := s.config.Clone()
			r.state.LogLevel = live.Log.Level
			switch field {
			case "log changed":
				r.state.LogLevel = "debug"
			case "log synced":
				s.config.Log.Level, r.state.LogLevel = "debug", "debug"
			case "mode":
				r.state.Mode = "direct"
			case "node":
				live.Nodes[0].Outbound = []byte(`{"type":"socks","server":"127.0.0.1","server_port":1082}`)
			case "DHCP":
				live.DNS.DHCPIntranet = []spec.DHCPIntranetRule{{ServerIP: "10.0.0.2", Suffixes: []string{"corp.test"}}}
			}
			r.state.StartupDigest = live.StartupDigest()
			if err := s.reconfigure(t.Context(), s.snapshot()); err != nil {
				t.Fatal(err)
			}
			if (r.starts == 1) != (field == "same" || field == "log synced") {
				t.Fatalf("starts=%d", r.starts)
			}
			if s.state(t.Context()).StartupDigest != "" {
				t.Fatal("internal digest exposed to the UI")
			}
		})
	}
}

func (r *liveEditRemote) Stop(ctx context.Context) error {
	r.stops++
	return r.remoteFixture.Stop(ctx)
}
func (r *liveEditRemote) SelectNode(ctx context.Context, group, node string) error {
	r.writes++
	return r.sceneTestRemote.SelectNode(ctx, group, node)
}

func TestReconfigureComparesEffectiveTunDNS(t *testing.T) {
	s, r := configured(t)
	previous := s.config.Clone()
	previous.Inbound.Tun.Enabled = true
	live := previous.Clone()
	live.DNS.Strategy = "ipv4_only"
	r.state.StartupDigest = live.StartupDigest()
	for _, tc := range []struct {
		strategy string
		ipv6     bool
		same     bool
	}{
		{"prefer_ipv4", false, true},
		{"prefer_ipv6", false, true},
		{"prefer_ipv4", true, false},
		{"ipv6_only", false, false},
		{"ipv4_only", true, true},
	} {
		candidate := previous.Clone()
		candidate.DNS.Strategy = tc.strategy
		got := sameRuntimeConfig(r.state, previous, candidate, func() bool { return tc.ipv6 })
		if got != tc.same || candidate.DNS.Strategy != tc.strategy {
			t.Errorf("strategy=%s ipv6=%v: equivalent=%v saved=%s", tc.strategy, tc.ipv6, got, candidate.DNS.Strategy)
		}
	}
}

func TestReconfigureEquivalentCommitsOnlyNecessarySelections(t *testing.T) {
	for _, fault := range []string{"metadata", "select", "save error", "lost reply", "ignored"} {
		t.Run(fault, func(t *testing.T) {
			s, _ := configured(t)
			n := s.config.Nodes[0]
			n.ID, n.Tag = "work", "work"
			s.config.Nodes = append(s.config.Nodes, n)
			r := &liveEditRemote{}
			s.remote = r
			if err := s.startConfig(t.Context(), s.config); err != nil {
				t.Fatal(err)
			}
			disk := &inMemoryStore{}
			s.storage = disk
			before := s.revision
			next := s.snapshot()
			next.Favorites["test"] = true
			next.Config.Nodes[0].Outbound = append([]byte("  "), next.Config.Nodes[0].Outbound...)
			if fault != "metadata" {
				next.Selected["proxy"] = "work"
			}
			switch fault {
			case "lost reply":
				r.fail = "selection"
			case "ignored":
				r.ignoreSelection = true
			case "save error":
				s.storage = failingStorage{}
			}
			err := s.reconfigure(t.Context(), next)
			if r.starts != 1 || r.stops != 0 {
				t.Fatalf("unnecessary restart: starts=%d stops=%d", r.starts, r.stops)
			}
			if fault != "metadata" && fault != "select" {
				if err == nil || r.live["proxy"] != "test" || s.revision != before || s.favorites["test"] || len(disk.data) != 0 {
					t.Fatalf("failed transaction: live=%v revision=%d err=%v", r.live, s.revision, err)
				}
				return
			}
			var saved savedSession
			if err != nil || json.Unmarshal(disk.data, &saved) != nil || !saved.Favorites["test"] || s.revision != before+1 {
				t.Fatalf("metadata not committed: %v", err)
			}
			if fault == "metadata" && r.writes != 0 {
				t.Fatal("rewrote an unchanged selection")
			}
			if fault == "select" && (r.writes != 1 || r.live["proxy"] != "work" || saved.Selected["proxy"] != "work") {
				t.Fatalf("selections: live=%v saved=%v", r.live, saved.Selected)
			}
		})
	}
}

func TestReconfigureAfterAliasOnlyEditKeepsRunningCore(t *testing.T) {
	s, r := configured(t)
	if err := s.startConfig(t.Context(), s.config); err != nil {
		t.Fatal(err)
	}
	r.state.StartupDigest = s.config.StartupDigest()
	disk := &inMemoryStore{}
	s.storage = disk
	if err := (&Nodes{s}).SetAlias(t.Context(), "test", "Home"); err != nil {
		t.Fatal(err)
	}
	if err := s.reconfigure(t.Context(), s.snapshot()); err != nil {
		t.Fatal(err)
	}
	var saved savedSession
	if err := json.Unmarshal(disk.data, &saved); err != nil {
		t.Fatal(err)
	}
	if r.starts != 1 || s.config.Nodes[0].Alias != "Home" || saved.Config.Nodes[0].Alias != "Home" {
		t.Fatalf("starts=%d live alias=%q saved alias=%q", r.starts, s.config.Nodes[0].Alias, saved.Config.Nodes[0].Alias)
	}
}

func TestReconfigureIgnoresOutboundObjectKeyOrder(t *testing.T) {
	for _, source := range []string{"legacy", "digest"} {
		t.Run(source, func(t *testing.T) {
			s, r := configured(t)
			if err := s.startConfig(t.Context(), s.config); err != nil {
				t.Fatal(err)
			}
			if source == "digest" {
				r.state.StartupDigest = s.config.StartupDigest()
			}
			next := s.snapshot()
			next.Config.Nodes[0].Outbound = []byte(`{"server_port":1080,"server":"127.0.0.1","type":"socks"}`)
			next.Favorites["test"] = true
			if err := s.reconfigure(t.Context(), next); err != nil || r.starts != 1 || !s.favorites["test"] {
				t.Fatalf("reordered object should only commit metadata: starts=%d, err=%v", r.starts, err)
			}
		})
	}
}

func TestReconfigureRestartsForRuntimeChanges(t *testing.T) {
	for name, change := range map[string]func(*spec.RunSpec){
		"node": func(s *spec.RunSpec) {
			s.Nodes[0].Outbound = []byte(`{"type":"socks","server":"127.0.0.1","server_port":1081}`)
		},
		"group": func(s *spec.RunSpec) {
			s.Groups = []spec.Group{{ID: "g", Name: "select", Type: "select", Members: []string{"test"}}}
		},
		"apps": func(s *spec.RunSpec) {
			s.AppGroups = []spec.AppGroup{{ID: "apps", Name: "apps", Apps: []string{"app.exe"}}}
		},
		"rules": func(s *spec.RunSpec) { s.Rules = spec.DefaultRules() },
		"sets": func(s *spec.RunSpec) {
			s.RuleSets = []spec.RuleSet{{ID: "custom", Name: "Custom", URL: "https://example.com/custom.srs"}}
		},
		"route":   func(s *spec.RunSpec) { s.Route.BlockQUIC = true },
		"DNS":     func(s *spec.RunSpec) { s.DNS.Remote = "https://8.8.8.8/dns-query" },
		"inbound": func(s *spec.RunSpec) { s.Inbound.MixedPort++ },
		"mode":    func(s *spec.RunSpec) { s.Mode = "direct" },
		"log":     func(s *spec.RunSpec) { s.Log.Level = "warn" },
		"bridge": func(s *spec.RunSpec) {
			s.XrayBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "xray.exe"), SHA256: strings.Repeat("a", 64)}
		},
		"OMHY bridge": func(s *spec.RunSpec) {
			s.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "oh-my-hysteria.exe"), SHA256: strings.Repeat("b", 64)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, r := configured(t)
			if err := s.startConfig(t.Context(), s.config); err != nil {
				t.Fatal(err)
			}
			next := s.snapshot()
			change(&next.Config)
			if err := s.reconfigure(t.Context(), next); err != nil || r.starts != 2 {
				t.Fatalf("starts=%d, err=%v", r.starts, err)
			}
		})
	}
}
