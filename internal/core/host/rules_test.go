package host

import (
	"context"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

func TestRuleTesterUsesEngineAndReportsResolutionBoundary(t *testing.T) {
	s := spec.Default()
	s.Rules = []spec.Rule{{ID: "browser", Name: "Browser", Enabled: true, Apps: []string{"chrome.exe"}, Hosts: []string{"*.example.com"}, Ports: []string{"443"}, Network: "tcp", Action: "block"}}
	h := New()
	input := telemetry.RuleTestRequest{Config: s, App: `C:\Apps\CHROME.EXE`, Host: "api.example.com", Port: 443, Network: "tcp"}
	result, err := h.TestRule(context.Background(), input)
	if err != nil || result.MatchedRuleID != "browser" || result.Action != "block" {
		t.Fatalf("engine mismatch: %+v %v", result, err)
	}
	input.App = `C:\other.exe`
	result, err = h.TestRule(context.Background(), input)
	if err != nil || result.MatchedRuleID != "builtin-default" {
		t.Fatalf("default mismatch: %+v %v", result, err)
	}
	input.Host = "127.0.0.1"
	result, err = h.TestRule(context.Background(), input)
	if err != nil || result.MatchedRuleID != "builtin-lan" {
		t.Fatalf("LAN mismatch: %+v %v", result, err)
	}
	input.Host = "api.example.com"
	input.Config.Rules[0].Apps = []string{}
	input.Config.Rules[0].Hosts = []string{"203.0.113.0/24"}
	input.Config.Rules[0].ResolveBefore = true
	result, err = h.TestRule(context.Background(), input)
	if err != nil || result.Stage != "dns-required" || result.Action != "" {
		t.Fatalf("unresolved DNS represented as definite result: %+v %v", result, err)
	}
	input.Port = 0
	if _, err = h.TestRule(context.Background(), input); err == nil {
		t.Fatal("invalid port accepted")
	}
}

func TestRuleTesterUsesPerRuleQUICRejectBeforeDirectFragment(t *testing.T) {
	s := spec.Default()
	s.Rules = []spec.Rule{{ID: "r-frag", Name: "Frag", Enabled: true, Network: "any", Action: "direct_fragment", Hosts: []string{"example.org"}}}
	input := telemetry.RuleTestRequest{Config: s, Host: "example.org", Port: 443, Network: "udp"}
	got, err := New().TestRule(context.Background(), input)
	if err != nil || got.MatchedRuleID != "r-frag" || got.Action != "block" {
		t.Fatalf("incorrect first action %+v %v", got, err)
	}
}

func TestRuleTesterRespectsRuntimePrivacyGuards(t *testing.T) {
	s := spec.Default()
	s.Route.BlockQUIC = true
	s.Inbound.Tun.Enabled = true
	s.DNS.Strategy = "ipv4_only"
	h := New()
	for _, tc := range []struct {
		host, network string
		want          string
	}{
		{"203.0.113.4", "udp", "block"}, {"2001:db8::1", "tcp", "block"}, {"fd00::1", "udp", "direct"},
	} {
		got, err := h.TestRule(context.Background(), telemetry.RuleTestRequest{Config: s, Host: tc.host, Port: 443, Network: tc.network})
		if err != nil || got.Action != tc.want || got.Stage != "matched" {
			t.Errorf("%s/%s: %+v %v", tc.host, tc.network, got, err)
		}
	}
}

func TestRuleTesterReportsYouTubeQUICFallbackGuard(t *testing.T) {
	s := spec.Default()
	s.Inbound.Tun.Enabled = true
	s.Route.BlockQUIC = false
	input := telemetry.RuleTestRequest{Config: s, Host: "rr1---sn-abc.googlevideo.com", Port: 443, Network: "udp"}
	got, err := New().TestRule(context.Background(), input)
	if err != nil || got.Action != "block" || got.MatchedRuleName != "YouTube QUIC TCP Fallback" {
		t.Fatalf("YouTube QUIC rule test = %+v, %v", got, err)
	}
}

func TestRuleTesterDoesNotWidenNetworkOnlyRejectRule(t *testing.T) {
	s := spec.Default()
	s.Rules = []spec.Rule{{ID: "tcp", Name: "TCP only", Enabled: true, Network: "tcp", Action: "block"}}
	result, err := New().TestRule(context.Background(), telemetry.RuleTestRequest{Config: s, Host: "example.com", Port: 443, Network: "udp"})
	if err != nil || result.MatchedRuleID != "builtin-default" {
		t.Fatalf("TCP-only rule matched UDP: %+v %v", result, err)
	}
}
