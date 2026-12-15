package host

import (
	"context"
	"net"
	"strings"
	"testing"

	"ferry/internal/routing"
	"ferry/internal/spec"
)

func TestCoreStartsOfflineWithBundledCatalogAndLazyPreset(t *testing.T) {
	if !hasClashAPI {
		t.Skip("requires full tags")
	}
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "n", Tag: "n", Outbound: []byte(`{"type":"socks","server":"127.0.0.1","server_port":1080}`)}}
	s.RuleSets = routing.CommunityRuleSets()
	var err error
	s, err = routing.BuildLazyPreset(s, routing.DefaultLazyPresetOptions())
	if err != nil {
		t.Fatal(err)
	}
	s.Rules = append(s.Rules[:len(s.Rules)-1], spec.Rule{ID: "bundled-all", Name: "All bundled sets", Enabled: true, Hosts: []string{
		"geosite:cn", "geosite:geolocation-!cn", "geoip:cn", "geoip:private",
		"ruleset:github", "ruleset:google",
	}, Network: "any", Action: "proxy", TargetID: "proxy"}, s.Rules[len(s.Rules)-1])
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Inbound.MixedPort = uint16(probe.Addr().(*net.TCPAddr).Port)
	_ = probe.Close()
	h := NewWithRuleSets(t.TempDir())
	defer h.Stop(context.Background())
	if err := h.Start(context.Background(), s); err != nil {
		t.Fatalf("offline bundled core failed to start: %v", err)
	}
	if h.Status().Status != "running" {
		t.Fatalf("core status = %s", h.Status().Status)
	}
}

func TestCoreStartsWithMissingThirdPartyRuleSetAndWarns(t *testing.T) {
	if !hasClashAPI {
		t.Skip("requires full tags")
	}
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "n", Tag: "n", Outbound: []byte(`{"type":"socks","server":"127.0.0.1","server_port":1080}`)}}
	s.RuleSets = []spec.RuleSet{{ID: "private-feed", Name: "Private feed", URL: "https://example.com/private.srs"}}
	s.Rules = append(s.Rules[:len(s.Rules)-1], spec.Rule{ID: "private-feed-rule", Name: "Private feed", Enabled: true, Hosts: []string{"ruleset:private-feed"}, Network: "any", Action: "proxy", TargetID: "proxy"}, s.Rules[len(s.Rules)-1])
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Inbound.MixedPort = uint16(probe.Addr().(*net.TCPAddr).Port)
	_ = probe.Close()
	h := NewWithRuleSets(t.TempDir())
	defer h.Stop(context.Background())
	if err := h.Start(context.Background(), s); err != nil {
		t.Fatalf("missing third-party set blocked startup: %v", err)
	}
	logs := h.logs.snapshot(0, 50)
	for _, entry := range logs {
		if strings.Contains(entry.Message, "private-feed") && strings.Contains(entry.Message, "empty set") {
			return
		}
	}
	t.Fatalf("missing rule-set warning not recorded: %+v", logs)
}
