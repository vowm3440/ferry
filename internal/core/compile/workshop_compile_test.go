package compile

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	corejson "github.com/sagernet/sing/common/json"
)

func TestCompileTLSFragmentStaticHostsAndStickyFallbackBuildsRealBox(t *testing.T) {
	cfg := spec.Default()
	cfg.Nodes = []spec.Node{
		{ID: "n1", Tag: "HK-1", Alias: "香港主力", Outbound: json.RawMessage(`{"type":"socks","server":"198.51.100.1","server_port":1080,"version":"5"}`)},
		{ID: "n2", Tag: "JP-1", Outbound: json.RawMessage(`{"type":"socks","server":"198.51.100.2","server_port":1080,"version":"5"}`)},
	}
	cfg.Groups = []spec.Group{
		{
			ID:             "g-fb",
			Name:           "AI 故障转移",
			Type:           "fallback",
			Members:        []string{"n1", "n2"},
			TestURL:        "https://www.gstatic.com/generate_204",
			Interval:       "3m",
			InterruptExist: true,
		},
	}
	cfg.DNS.Hosts = []spec.HostEntry{
		{Domain: "github.com", IPs: []string{"140.82.114.4"}},
		{Domain: "nas.lan", IPs: []string{"192.168.1.10", "fe80::1"}},
	}
	defaults := spec.DefaultRules()
	cfg.Rules = []spec.Rule{
		defaults[0],
		{
			ID:      "r-frag",
			Name:    "GitHub 直连抗干扰",
			Enabled: true,
			Network: "any",
			Action:  "direct_fragment",
			Hosts:   []string{"github.com", "*.githubusercontent.com"},
			Ports:   []string{"443"},
		},
		defaults[1],
	}
	opts, err := Compile(cfg)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	raw, err := corejson.MarshalContext(boxinclude.Context(context.Background()), opts)
	if err != nil {
		t.Fatalf("MarshalContext failed: %v", err)
	}
	text := string(raw)
	for _, needle := range []string{
		`"tls_fragment":true`,
		`"tls_record_fragment":true`,
		`"action":"reject"`,
		`"action":"resolve"`,
		`"server":"__dns_remote"`,
		`"type":"hosts"`,
		`"__dns_hosts"`,
		`"type":"selector"`,
		`"default":"n1"`,
		`"interrupt_exist_connections":true`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("compiled JSON missing %s:\n%s", needle, text)
		}
	}
	if strings.Contains(text, `"tolerance":5000`) {
		t.Fatalf("fallback group must compile as ordered selector, not urltest tolerance 5000:\n%s", text)
	}
	instance, err := box.New(box.Options{Context: boxinclude.Context(context.Background()), Options: opts})
	if err != nil {
		t.Fatalf("sing-box rejected compiled TLS fragment / Hosts / Fallback options: %v", err)
	}
	if len(instance.Router().Rules()) != len(CompiledRuleMeta(cfg)) {
		t.Fatalf("router rule count %d != CompiledRuleMeta count %d", len(instance.Router().Rules()), len(CompiledRuleMeta(cfg)))
	}
	_ = instance.Close()
}
