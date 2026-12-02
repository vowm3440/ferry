package host

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

func hostRuleSet(t *testing.T, root, id string, rule option.DefaultHeadlessRule) {
	t.Helper()
	var b bytes.Buffer
	if err := srs.Write(&b, option.PlainRuleSet{Rules: []option.HeadlessRule{{Type: "default", DefaultOptions: rule}}}, C.RuleSetVersionCurrent); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, id+".srs"), b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRuleSetsUseOfflineCoreMatcherAndPreserveOuterConditions(t *testing.T) {
	root := t.TempDir()
	hostRuleSet(t, root, "geosite-cn", option.DefaultHeadlessRule{Domain: []string{"example.cn"}})
	hostRuleSet(t, root, "geoip-cn", option.DefaultHeadlessRule{IPCIDR: []string{"203.0.113.0/24"}})
	h := NewWithRuleSets(root)
	s := spec.Default()
	s.Rules = []spec.Rule{{ID: "set", Name: "set", Enabled: true, Hosts: []string{"geosite:cn", "geoip:cn"}, Ports: []string{"443"}, Network: "tcp", Action: "block", ResolveBefore: true}}
	for _, tc := range []struct {
		host          string
		port          int
		wantID, stage string
	}{
		{"example.cn", 443, "set", "matched"}, {"203.0.113.5", 443, "set", "matched"}, {"example.cn", 80, "builtin-default", "matched"}, {"unresolved.example", 443, "set", "dns-required"},
	} {
		result, err := h.TestRule(context.Background(), telemetry.RuleTestRequest{Config: s, Host: tc.host, Port: tc.port, Network: "tcp"})
		if err != nil || result.MatchedRuleID != tc.wantID || result.Stage != tc.stage {
			t.Fatalf("%s:%d => %+v %v", tc.host, tc.port, result, err)
		}
	}
}

func TestCoreStartsFromCachedRuleSetsWithoutNetwork(t *testing.T) {
	if !hasClashAPI {
		t.Skip("requires full tags")
	}
	root := t.TempDir()
	hostRuleSet(t, root, "geosite-cn", option.DefaultHeadlessRule{Domain: []string{"example.cn"}})
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "n", Tag: "n", Outbound: []byte(`{"type":"socks","server":"127.0.0.1","server_port":1080}`)}}
	s.Rules = []spec.Rule{{ID: "set", Name: "set", Enabled: true, Hosts: []string{"geosite:cn"}, Network: "any", Action: "block"}}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Inbound.MixedPort = uint16(probe.Addr().(*net.TCPAddr).Port)
	probe.Close()
	h := NewWithRuleSets(root)
	defer h.Stop(context.Background())
	if err := h.Start(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if h.Status().Status != "running" {
		t.Fatal("offline core did not start")
	}
}

func TestResolveSafeProxyOutboundRefusesDirectAndBlock(t *testing.T) {
	if !hasClashAPI {
		t.Skip("requires full tags")
	}
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "n1", Tag: "n1", Outbound: []byte(`{"type":"socks","server":"198.51.100.1","server_port":1080,"version":"5"}`)}}
	s.Groups = []spec.Group{{ID: "g1", Name: "G1", Type: "select", Members: []string{"__direct", "n1", "__block"}}}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Inbound.MixedPort = uint16(probe.Addr().(*net.TCPAddr).Port)
	probe.Close()
	h := NewWithRuleSets(t.TempDir())
	defer h.Stop(context.Background())
	if err := h.Start(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	running := h.active()
	// Initially g1 selects __direct -> must be refused!
	if _, ok := resolveSafeProxyOutbound(running.box, "g1"); ok {
		t.Fatal("resolveSafeProxyOutbound must refuse selector pointing to __direct")
	}
	// Select __block -> must be refused!
	if err := h.SelectNode(context.Background(), "g1", "__block"); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolveSafeProxyOutbound(running.box, "g1"); ok {
		t.Fatal("resolveSafeProxyOutbound must refuse selector pointing to __block")
	}
	// Select n1 (socks) -> must succeed!
	if err := h.SelectNode(context.Background(), "g1", "n1"); err != nil {
		t.Fatal(err)
	}
	out, ok := resolveSafeProxyOutbound(running.box, "g1")
	if !ok || out.Tag() != "n1" {
		t.Fatalf("expected resolved safe outbound n1, got ok=%v out=%v", ok, out)
	}
}

func TestDNSRuleRejectsPureIPCustomRuleSetBeforeBoxStart(t *testing.T) {
	if !hasClashAPI {
		t.Skip("requires full tags")
	}
	root := t.TempDir()
	hostRuleSet(t, root, "custom-ips", option.DefaultHeadlessRule{IPCIDR: []string{"203.0.113.0/24"}})
	hostRuleSet(t, root, "custom-doms", option.DefaultHeadlessRule{Domain: []string{"example.cn"}})

	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "n1", Tag: "n1", Outbound: []byte(`{"type":"socks","server":"127.0.0.1","server_port":1080,"version":"5"}`)}}
	s.DNS.Mode = "fakeip"
	s.RuleSets = []spec.RuleSet{
		{ID: "custom-ips", Name: "IP Only", URL: "https://example.com/ips.srs"},
		{ID: "custom-doms", Name: "Domains", URL: "https://example.com/doms.srs"},
	}
	s.DNS.Rules = []spec.DNSRule{
		{ID: "d-ip", Name: "Bad IP DNS", Enabled: true, Domains: []string{"ruleset:custom-ips"}, Server: "direct"},
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s.Inbound.MixedPort = uint16(probe.Addr().(*net.TCPAddr).Port)
	probe.Close()

	h := NewWithRuleSets(root)
	defer h.Stop(context.Background())
	if err := h.Start(context.Background(), s); err == nil || !strings.Contains(err.Error(), "分流 DNS 规则仅支持域名规则集") {
		t.Fatalf("expected clear userError rejecting pure-IP rule-set in DNS.Rules, got: %v", err)
	}

	// Switching to a domain custom rule-set must start cleanly.
	s.DNS.Rules = []spec.DNSRule{
		{ID: "d-dom", Name: "Good Domain DNS", Enabled: true, Domains: []string{"ruleset:custom-doms"}, Server: "direct"},
	}
	if err := h.Start(context.Background(), s); err != nil {
		t.Fatalf("expected domain custom rule-set in DNS.Rules to start cleanly, got: %v", err)
	}
}
