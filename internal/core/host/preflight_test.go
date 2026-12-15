package host

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/core/rulesets"
	"ferry/internal/core/xraybridge"
	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
)

func bridgeSpec() spec.RunSpec {
	s := spec.Default()
	s.XrayBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(os.TempDir(), "xray.exe"), SHA256: strings.Repeat("a", 64)}
	s.Nodes = []spec.Node{{ID: "x", Tag: "XHTTP", Outbound: []byte(`{"type":"vless","server":"cdn.example.com","server_port":443,"uuid":"11111111-1111-1111-1111-111111111111","transport":{"type":"xhttp","path":"/xh","mode":"auto"}}`)}}
	return s
}

func TestPreflightRejectsBeforeBridgeStart(t *testing.T) {
	for _, tc := range []string{"invalid", "empty", "structure", "missing", "corrupt", "canceled"} {
		t.Run(tc, func(t *testing.T) {
			root := t.TempDir()
			h := New()
			h.ruleSets = rulesets.New(root)
			s := bridgeSpec()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch tc {
			case "invalid":
				s.Mode = "invalid"
			case "empty":
				s.Nodes = nil
			case "structure":
				s.Nodes = append(s.Nodes, spec.Node{ID: "invalid", Tag: "invalid", Outbound: []byte(`{"type":"vless","server":"v.example.com","server_port":443,"uuid":"11111111-1111-1111-1111-111111111111","encryption":"none"}`)})
				if err := s.Validate(); err != nil {
					t.Fatalf("fixture should pass basic validation: %v", err)
				}
			case "missing", "corrupt":
				s.Rules = []spec.Rule{{ID: "geo", Name: "geo", Enabled: true, Hosts: []string{"geosite:cn"}, Network: "any", Action: "block"}}
				if tc == "corrupt" {
					if err := os.WriteFile(filepath.Join(root, "geosite-cn.srs"), []byte("invalid"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			case "canceled":
				cancel()
			}
			start := func(context.Context, spec.XrayBridgeConfig, []spec.ParsedNode, bool) (*xraybridge.Process, map[string]xraybridge.Endpoint, error) {
				t.Error("attempted bridge start before preflight completed")
				return nil, nil, nil
			}
			if _, _, err := h.prepareOptions(ctx, s, bridgeStarters{xray: start}); err == nil || strings.Contains(err.Error(), "Clash API") {
				t.Fatalf("no preflight error: %v", err)
			}
		})
	}
}

func TestPreflightRequiresCustomRuleSetsBeforeBridgeStart(t *testing.T) {
	for _, source := range []string{"route", "dns"} {
		t.Run(source, func(t *testing.T) {
			h := NewWithRuleSets(t.TempDir())
			s := bridgeSpec()
			s.RuleSets = []spec.RuleSet{{ID: "custom", Name: "Custom", URL: "https://example.com/custom.srs"}}
			if source == "route" {
				s.Rules = []spec.Rule{{ID: "custom-rule", Name: "Custom", Enabled: true, Hosts: []string{"ruleset:custom"}, Network: "any", Action: "block"}}
			} else {
				s.DNS.Rules = []spec.DNSRule{{ID: "split", Name: "Split", Enabled: true, Domains: []string{"ruleset:custom"}, Server: "direct"}}
			}
			if err := s.Validate(); err != nil {
				t.Fatal(err)
			}
			start := func(context.Context, spec.XrayBridgeConfig, []spec.ParsedNode, bool) (*xraybridge.Process, map[string]xraybridge.Endpoint, error) {
				t.Error("started a child with a missing custom rule set")
				return nil, nil, nil
			}
			if _, _, err := h.prepareOptions(t.Context(), s, bridgeStarters{xray: start}); err == nil || !strings.Contains(err.Error(), "规则集") {
				t.Fatalf("expected missing rule-set error, got %v", err)
			}
		})
	}
}

func TestFailedPreflightPreservesCustomCatalogue(t *testing.T) {
	root := t.TempDir()
	h := New()
	h.ruleSets = rulesets.New(root)
	before := spec.RuleSet{ID: "old", Name: "Old", URL: "https://example.com/old.srs"}
	if err := h.RuleSetSync(t.Context(), []spec.RuleSet{before}); err != nil {
		t.Fatal(err)
	}
	hostRuleSet(t, root, before.ID, option.DefaultHeadlessRule{Domain: []string{"test.example"}})
	s := bridgeSpec()
	s.RuleSets = []spec.RuleSet{{ID: "new", Name: "New", URL: "https://example.com/new.srs"}}
	s.Rules = []spec.Rule{{ID: "geo", Name: "geo", Enabled: true, Hosts: []string{"geosite:cn"}, Network: "any", Action: "block"}}
	if _, _, err := h.prepareOptions(t.Context(), s, bridgeStarters{}); err == nil {
		t.Fatal("missing built-in rule set passed validation")
	}
	if _, err := h.ruleSets.Load(before.ID); err != nil {
		t.Fatalf("failed preflight replaced the current catalogue: %v", err)
	}
}

func TestPreflightReusesCheckedRuleSetsForBridge(t *testing.T) {
	if !hasClashAPI {
		t.Skip("requires controller")
	}
	root := t.TempDir()
	h := NewWithRuleSets(root)
	hostRuleSet(t, root, "geosite-cn", option.DefaultHeadlessRule{Domain: []string{"example.cn"}})
	s := bridgeSpec()
	s.Rules = []spec.Rule{{ID: "geo", Name: "geo", Enabled: true, Hosts: []string{"geosite:cn"}, Network: "any", Action: "block"}}
	digest := s.StartupDigest()
	start := func(context.Context, spec.XrayBridgeConfig, []spec.ParsedNode, bool) (*xraybridge.Process, map[string]xraybridge.Endpoint, error) {
		s.Nodes[0].Outbound[0] = '!'
		if err := os.WriteFile(filepath.Join(root, "geosite-cn.srs"), []byte("changed"), 0600); err != nil {
			t.Error(err)
		}
		return nil, map[string]xraybridge.Endpoint{"x": {Port: 4242, Username: "user", Password: "pass"}}, nil
	}
	cfg, _, err := h.prepareOptions(t.Context(), s, bridgeStarters{xray: start})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.startupDigest != digest || cfg.nodes[0].Fields["server"] != "cdn.example.com" {
		t.Fatal("startup digest or log fields diverged from the validated plan")
	}
	if len(cfg.options.Route.RuleSet) != 1 || cfg.options.Outbounds[0].Type != "socks" || cfg.options.Outbounds[0].Options.(*option.SOCKSOutboundOptions).ServerPort != 4242 {
		t.Fatal("final config lost validated rules or bridge endpoint")
	}
}
