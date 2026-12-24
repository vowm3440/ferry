package host

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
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

func TestRulePlansReuseCanonicalConfigAndIsolateCallerMutation(t *testing.T) {
	h := New()
	config := spec.Default()
	config.Rules = []spec.Rule{{ID: "one", Name: "One", Enabled: true, Network: "tcp", Hosts: []string{"first.example"}, Action: "block"}}
	a, err := h.testPlans.get(config)
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.testPlans.get(config)
	if err != nil || a != b {
		t.Fatal("identical configuration did not reuse a plan")
	}
	config.Rules[0].Hosts[0] = "second.example"
	c, err := h.testPlans.get(config)
	if err != nil || c == a || !bytes.Contains(a.encoded, []byte("first.example")) || bytes.Contains(a.encoded, []byte("second.example")) {
		t.Fatal("caller mutation changed cached plan")
	}
}

func TestRulePlanBuildsOnlyStepsThroughMatchedRule(t *testing.T) {
	h := New()
	config := spec.Default()
	config.Rules = []spec.Rule{
		{ID: "first", Name: "First", Enabled: true, Network: "any", Hosts: []string{"192.0.2.0/24"}, ResolveBefore: true, Action: "block"},
		{ID: "later", Name: "Later", Enabled: true, Network: "any", Hosts: []string{"later.example"}, Action: "block"},
	}
	input := telemetry.RuleTestRequest{Config: config, Host: "192.0.2.5", Port: 443, Network: "tcp"}
	result, err := h.TestRule(context.Background(), input)
	if err != nil || result.MatchedRuleID != "first" {
		t.Fatalf("unexpected rule result: %+v, %v", result, err)
	}
	plan, err := h.testPlans.get(config)
	if err != nil {
		t.Fatal(err)
	}
	var matched, resolved, later bool
	for i := range plan.rules {
		switch plan.rules[i].rule(config).ID {
		case "first":
			matched = plan.rules[i].match.encoded != nil
			resolved = plan.rules[i].resolve.encoded != nil
		case "later":
			later = plan.rules[i].match.encoded != nil
		}
	}
	if !matched || resolved || later {
		t.Fatalf("plan prepared past the matched stage: matched=%t resolved=%t later=%t", matched, resolved, later)
	}
}

func TestRulePlanConcurrentLazyPreparation(t *testing.T) {
	h := New()
	config := spec.Default()
	config.Rules = []spec.Rule{{ID: "first", Name: "First", Enabled: true, Network: "any", Hosts: []string{"match.example"}, Action: "block"}}
	input := telemetry.RuleTestRequest{Config: config, Host: "match.example", Port: 443, Network: "tcp"}
	const workers = 16
	results := make(chan struct {
		result telemetry.RuleTestResult
		err    error
	}, workers)
	var group sync.WaitGroup
	group.Add(workers)
	for range workers {
		go func() {
			defer group.Done()
			result, err := h.TestRule(context.Background(), input)
			results <- struct {
				result telemetry.RuleTestResult
				err    error
			}{result, err}
		}()
	}
	group.Wait()
	close(results)
	for item := range results {
		if item.err != nil || item.result.MatchedRuleID != "first" {
			t.Fatalf("concurrent TestRule result: %+v, %v", item.result, item.err)
		}
	}
}

func TestTestPlanCacheAccountsExpandedAppTemplates(t *testing.T) {
	apps := make([]string, spec.MaxRuleItems)
	for i := range apps {
		apps[i] = fmt.Sprintf("%01020d.exe", i)
	}
	config := spec.Default()
	config.AppGroups = []spec.AppGroup{{ID: "large", Name: "Large", Apps: apps}}
	config.Rules = make([]spec.Rule, 64)
	for i := range config.Rules {
		config.Rules[i] = spec.Rule{
			ID: fmt.Sprintf("rule-%d", i), Name: "Large app group", Enabled: true,
			Apps: []string{"@group:large"}, Hosts: []string{"example.com"}, Network: "any", Action: "block",
		}
	}
	cache := &testPlanCache{}
	plan, err := cache.get(config)
	if err != nil {
		t.Fatal(err)
	}
	retained := len(plan.encoded)
	for i := range plan.rules {
		step := &plan.rules[i]
		if step.ruleIndex < 0 {
			continue
		}
		rule := step.rule(config)
		if err := step.prepareReject(config, rule); err != nil {
			t.Fatal(err)
		}
		if err := step.prepareMatch(config, rule); err != nil {
			t.Fatal(err)
		}
		retained += len(step.match.encoded) + len(step.reject.encoded) + len(step.resolve.encoded)
	}
	if retained <= maxTestPlanBytes {
		t.Fatalf("test configuration retained only %d bytes; expected an oversized plan", retained)
	}
	if cache.bytes > maxTestPlanBytes || len(cache.entries) != 0 {
		t.Fatalf("oversized prepared plan remained cached: bytes=%d entries=%d retained=%d", cache.bytes, len(cache.entries), retained)
	}
}

func TestTestPlanCacheAccountsExpandedHostRanges(t *testing.T) {
	hosts := make([]string, spec.MaxRuleItems)
	for i := range hosts[:len(hosts)-1] {
		hosts[i] = fmt.Sprintf("2001:%04x::1-2001:%04x:ffff:ffff:ffff:ffff:ffff:fffe", i, i)
	}
	hosts[len(hosts)-1] = "trigger.example"
	config := spec.Default()
	config.Rules = make([]spec.Rule, 6)
	for i := range config.Rules {
		config.Rules[i] = spec.Rule{
			ID: fmt.Sprintf("range-%d", i), Name: "Expanded ranges", Enabled: true,
			Hosts: append([]string(nil), hosts...), Ports: []string{"443"}, Network: "any", Action: "direct_fragment",
		}
	}
	cache := &testPlanCache{}
	plan, err := cache.get(config)
	if err != nil {
		t.Fatal(err)
	}
	retained := len(plan.encoded)
	for i := range plan.rules {
		step := &plan.rules[i]
		if step.ruleIndex < 0 {
			continue
		}
		rule := step.rule(config)
		if err := step.prepareReject(config, rule); err != nil {
			t.Fatal(err)
		}
		if err := step.prepareMatch(config, rule); err != nil {
			t.Fatal(err)
		}
		if err := step.prepareResolve(config, rule); err != nil {
			t.Fatal(err)
		}
		retained += len(step.match.encoded) + len(step.reject.encoded) + len(step.resolve.encoded)
	}
	if retained <= maxTestPlanBytes {
		t.Fatalf("test configuration retained only %d bytes; expected an oversized plan", retained)
	}
	if cache.bytes > maxTestPlanBytes || len(cache.entries) != 0 {
		t.Fatalf("oversized prepared plan remained cached: bytes=%d entries=%d retained=%d", cache.bytes, len(cache.entries), retained)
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

func TestRuleSetMatchersAreReusedAcrossRequestsAndChangeWithDigest(t *testing.T) {
	root := t.TempDir()
	h := NewWithRuleSets(root)
	hostRuleSet(t, root, "geosite-cn", option.DefaultHeadlessRule{Domain: []string{"example.cn"}})
	input := telemetry.RuleTestRequest{Config: spec.Default(), Host: "example.cn", Port: 443, Network: "tcp"}
	ctx, first, _ := h.ruleTestContext(context.Background(), input.Config, input)
	a, err := first.load(ctx, "geosite-cn")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	ctx, second, _ := h.ruleTestContext(context.Background(), input.Config, input)
	b, err := second.load(ctx, "geosite-cn")
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if a[0] != b[0] {
		t.Fatal("headless matchers were rebuilt for unchanged exact bytes")
	}
	hostRuleSet(t, root, "geosite-cn", option.DefaultHeadlessRule{Domain: []string{"changed.cn"}})
	ctx, third, _ := h.ruleTestContext(context.Background(), input.Config, input)
	c, err := third.load(ctx, "geosite-cn")
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	if a[0] == c[0] {
		t.Fatal("changed exact bytes reused stale matcher")
	}
}

func TestTestRuleCacheKeysIncludeRuleSetMatchState(t *testing.T) {
	root := t.TempDir()
	hostRuleSet(t, root, "geosite-cn", option.DefaultHeadlessRule{Domain: []string{"example.cn"}})
	host := NewWithRuleSets(root)
	config := spec.Default()
	config.Rules = []spec.Rule{{
		ID: "set", Name: "Rule set", Enabled: true,
		Hosts: []string{"geosite:cn"}, Network: "any", Action: "block",
	}}
	matched, err := host.TestRule(context.Background(), telemetry.RuleTestRequest{
		Config: config, Host: "example.cn", Port: 443, Network: "tcp",
	})
	if err != nil || matched.MatchedRuleID != "set" {
		t.Fatalf("matching rule-set result = %+v, %v", matched, err)
	}
	unmatched, err := host.TestRule(context.Background(), telemetry.RuleTestRequest{
		Config: config, Host: "other.com", Port: 443, Network: "tcp",
	})
	if err != nil || unmatched.MatchedRuleID != spec.BuiltinDefaultRuleID {
		t.Fatalf("non-matching rule-set result = %+v, %v", unmatched, err)
	}
	if len(host.ruleCache.entries) != 3 {
		t.Fatalf("cache collapsed distinct rule-set states: got %d compiled rules", len(host.ruleCache.entries))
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
