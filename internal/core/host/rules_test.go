package host

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

type closeTrackingHeadlessRule struct{ closed *bool }

func (r closeTrackingHeadlessRule) Match(*adapter.InboundContext) bool { return false }
func (r closeTrackingHeadlessRule) String() string                     { return "test" }
func (r closeTrackingHeadlessRule) Close() error                       { *r.closed = true; return nil }

func TestRuleTesterStopsBeforeLoadingLaterRuleSet(t *testing.T) {
	s := spec.Default()
	s.RuleSets = []spec.RuleSet{{ID: "custom", Name: "Custom", URL: "https://example.com/custom.srs"}}
	s.Rules = []spec.Rule{
		{ID: "first", Name: "First", Enabled: true, Hosts: []string{"match.example"}, Network: "any", Action: "block"},
		{ID: "later", Name: "Later", Enabled: true, Hosts: []string{"ruleset:custom"}, Network: "any", Action: "direct"},
	}
	got, err := NewWithRuleSets(t.TempDir()).TestRule(context.Background(), telemetry.RuleTestRequest{Config: s, Host: "match.example", Port: 443, Network: "tcp"})
	if err != nil || got.MatchedRuleID != "first" {
		t.Fatalf("first rule did not short-circuit lazy rule-set loading: %+v, %v", got, err)
	}
}

func TestRuleTestContextCachesSetsAndClosesRules(t *testing.T) {
	root := t.TempDir()
	h := NewWithRuleSets(root)
	s := spec.Default()
	hostRuleSet(t, root, "geosite-cn", option.DefaultHeadlessRule{Domain: []string{"example.cn"}})
	input := telemetry.RuleTestRequest{Config: s, Host: "example.cn", Port: 443, Network: "tcp"}
	ctx, state, err := h.ruleTestContext(context.Background(), s, input)
	if err != nil {
		t.Fatal(err)
	}
	first, err := state.load(ctx, "geosite-cn")
	if err != nil {
		t.Fatal(err)
	}
	second, err := state.load(ctx, "geosite-cn")
	if err != nil || &first[0] != &second[0] {
		t.Fatal("same request did not reuse compiled rules")
	}
	closed := false
	state.sets["tracked"] = []adapter.HeadlessRule{closeTrackingHeadlessRule{closed: &closed}}
	if err := state.Close(); err != nil || !closed {
		t.Fatalf("compiled rule cleanup failed: closed=%v err=%v", closed, err)
	}
}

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

func BenchmarkTestRuleFirstHitAndRuleSetHit(b *testing.B) {
	root := b.TempDir()
	var data bytes.Buffer
	plain := option.PlainRuleSet{Rules: []option.HeadlessRule{{Type: C.RuleTypeDefault, DefaultOptions: option.DefaultHeadlessRule{Domain: []string{"example.com"}}}}}
	if err := srs.Write(&data, plain, C.RuleSetVersionCurrent); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "geosite-cn.srs"), data.Bytes(), 0600); err != nil {
		b.Fatal(err)
	}
	host := NewWithRuleSets(root)
	firstHit := spec.Default()
	firstHit.Rules = []spec.Rule{
		{ID: "first", Name: "First", Enabled: true, Hosts: []string{"example.com"}, Network: "any", Action: "block"},
		{ID: "set", Name: "Rule set", Enabled: true, Hosts: []string{"geosite:cn"}, Network: "any", Action: "block"},
	}
	setHit := spec.Default()
	setHit.Rules = []spec.Rule{{ID: "set", Name: "Rule set", Enabled: true, Hosts: []string{"geosite:cn"}, Network: "any", Action: "block"}}
	for _, test := range []struct {
		name   string
		config spec.RunSpec
	}{{"first-hit", firstHit}, {"rule-set-hit", setHit}} {
		b.Run(test.name, func(b *testing.B) {
			input := telemetry.RuleTestRequest{Config: test.config, Host: "example.com", Port: 443, Network: "tcp"}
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
