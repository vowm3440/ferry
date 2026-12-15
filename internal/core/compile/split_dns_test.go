package compile

import (
	"context"
	"encoding/json"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/option"
	corejson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/json/badoption"
	"github.com/sagernet/sing/service"
)

func TestCompileSplitDNSWithIntranetAndRuleSetsBeforeFakeIP(t *testing.T) {
	s := fixture()
	s.DNS.Mode = "fakeip"
	s.RuleSets = []spec.RuleSet{
		{ID: "apple-cn", Name: "Apple CN", URL: "https://example.com/apple-cn.srs"},
	}
	s.DNS.Servers = []spec.DNSServer{
		{ID: "corp-dns", Name: "Corp DNS", Address: "udp://10.0.0.53", Detour: "direct"},
	}
	s.DNS.Rules = []spec.DNSRule{
		{ID: "d-corp", Name: "Corp", Enabled: true, Domains: []string{"*.corp", "*.local"}, Server: "corp-dns"},
		{ID: "d-cn", Name: "CN", Enabled: true, Domains: []string{"geosite:cn", "ruleset:apple-cn"}, Server: "direct"},
		{ID: "d-off", Name: "Disabled", Enabled: false, Domains: []string{"*.disabled"}, Server: "remote"},
	}
	options, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	options.Route.RuleSet = []option.RuleSet{
		{Type: "inline", Tag: badoption.Listable[string]{"geosite-cn"}, InlineOptions: option.PlainRuleSet{Rules: []option.HeadlessRule{{Type: "default", DefaultOptions: option.DefaultHeadlessRule{Domain: []string{"example.cn"}}}}}},
		{Type: "inline", Tag: badoption.Listable[string]{"apple-cn"}, InlineOptions: option.PlainRuleSet{Rules: []option.HeadlessRule{{Type: "default", DefaultOptions: option.DefaultHeadlessRule{Domain: []string{"apple.com.cn"}}}}}},
	}
	rawRules, err := corejson.Marshal(options.DNS.Rules)
	if err != nil {
		t.Fatal(err)
	}
	var parsed []map[string]any
	if err := json.Unmarshal(rawRules, &parsed); err != nil {
		t.Fatal(err)
	}
	// Expected: [0]=direct, [1]=global fakeip, [2]=global HTTPS/SVCB NODATA, [3]=global remote, then bypasses and fallback.
	if len(parsed) != 8 || parsed[0]["clash_mode"] != "direct" || parsed[1]["clash_mode"] != "global" || parsed[1]["server"] != "__dns_fakeip" || parsed[2]["action"] != "predefined" || parsed[2]["rcode"] != "NOERROR" || parsed[3]["clash_mode"] != "global" || parsed[3]["server"] != "__dns_remote" || parsed[4]["server"] != "__dns_custom_corp-dns" || parsed[5]["server"] != "__dns_direct" || parsed[6]["server"] != "__dns_fakeip" || parsed[7]["action"] != "predefined" {
		t.Fatalf("unexpected DNS rule order (global & intranet/CN must precede catch-all fakeip): %v", parsed)
	}
	if options.DNS.IndependentCache {
		t.Fatal("independent_cache is deprecated in sing-box 1.14 and must not be set")
	}
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("sing-box rejected split DNS options: %v", err)
	}
	if len(instance.Router().Rules()) != len(CompiledRuleMeta(s)) {
		t.Fatalf("router rule count %d != CompiledRuleMeta count %d", len(instance.Router().Rules()), len(CompiledRuleMeta(s)))
	}
	_ = instance.Close()
}

func TestCompileIPv4OnlyCapturesAndRejectsPublicIPv6AndOmitsFakeIPv6(t *testing.T) {
	s := fixture()
	s.DNS.Mode = "fakeip"
	s.DNS.Strategy = "ipv4_only"
	s.Inbound.Tun = spec.Tun{Enabled: true, Stack: "mixed", StrictRoute: true, MTU: 1500}
	options, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	raw, err := corejson.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	inbounds := parsed["inbounds"].([]any)
	tun := inbounds[1].(map[string]any)
	addrs, ok := tun["address"].([]any)
	if !ok || len(addrs) != 2 || addrs[0] != "172.19.0.1/30" || addrs[1] != "fdfe:dcba:9876::1/126" {
		t.Fatalf("expected dual-stack TUN address to capture IPv6 leaks under ipv4_only, got %#v", tun["address"])
	}
	routeRules := parsed["route"].(map[string]any)["rules"].([]any)
	foundIPv6Reject := false
	for _, item := range routeRules {
		m := item.(map[string]any)
		if conditions, ok := m["rules"].([]any); ok && m["action"] == "reject" {
			for _, condition := range conditions {
				if condition.(map[string]any)["ip_version"] == float64(6) {
					foundIPv6Reject = true
				}
			}
		}
	}
	if !foundIPv6Reject {
		t.Fatalf("expected ip_version=6 reject rule in ipv4_only TUN mode, got %v", routeRules)
	}
	dns := parsed["dns"].(map[string]any)
	servers := dns["servers"].([]any)
	fakeip := servers[len(servers)-1].(map[string]any)
	if _, hasV6 := fakeip["inet6_range"]; hasV6 {
		t.Fatalf("expected no inet6_range in ipv4_only fakeip: %v", fakeip)
	}
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("sing-box rejected ipv4_only TUN config: %v", err)
	}
	if len(instance.Router().Rules()) != len(CompiledRuleMeta(s)) {
		t.Fatalf("router rule count %d != CompiledRuleMeta count %d", len(instance.Router().Rules()), len(CompiledRuleMeta(s)))
	}
	_ = instance.Close()
}

func TestCompileDirectProcessBypassesFakeIPSniff300msAndInterruptSelector(t *testing.T) {
	s := fixture()
	s.DNS.Mode = "fakeip"
	s.Rules = []spec.Rule{
		s.Rules[0],
		{
			ID: "r-wechat", Name: "WeChat Direct", Enabled: true,
			Apps: []string{"WeChat.exe"}, Network: "any", Action: "direct",
		},
		s.Rules[1],
	}
	options, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	raw, err := corejson.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatal(err)
	}
	dnsRules := parsed["dns"].(map[string]any)["rules"].([]any)
	foundProcDirect := false
	for _, item := range dnsRules {
		m := item.(map[string]any)
		if _, hasProc := m["process_path_regex"]; hasProc && m["server"] == "__dns_direct" {
			foundProcDirect = true
		}
	}
	if !foundProcDirect {
		t.Fatalf("expected direct process DNS rule before fakeip, got %v", dnsRules)
	}
	routeRules := parsed["route"].(map[string]any)["rules"].([]any)
	sniff := routeRules[0].(map[string]any)
	if sniff["action"] != "sniff" || sniff["timeout"] != "300ms" {
		t.Fatalf("expected sniff timeout 300ms, got %v", sniff)
	}
	outbounds := parsed["outbounds"].([]any)
	foundInterrupt := false
	for _, ob := range outbounds {
		m := ob.(map[string]any)
		if m["type"] == "selector" && m["interrupt_exist_connections"] == true {
			foundInterrupt = true
		}
	}
	if !foundInterrupt {
		t.Fatalf("expected selector interrupt_exist_connections=true, got %v", outbounds)
	}
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("sing-box rejected compiled config: %v", err)
	}
	_ = instance.Close()
}
