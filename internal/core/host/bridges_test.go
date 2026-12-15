package host

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/core/omhybridge"
	"ferry/internal/spec"
)

func dualBridgeSpec() spec.RunSpec {
	s := bridgeSpec()
	s.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(os.TempDir(), "omhy.exe"), SHA256: strings.Repeat("a", 64)}
	s.Nodes = append(s.Nodes, spec.Node{ID: "omhy", Tag: "OMHY", Outbound: []byte(`{"type":"oh-my-hysteria","server":"edge.example","server_port":443,"tls":{"enabled":true},"password":"remote-secret"}`)})
	return s
}

func TestOMHYPreflightRequiresRuleSets(t *testing.T) {
	s := dualBridgeSpec()
	s.Nodes = s.Nodes[1:]
	s.RuleSets = []spec.RuleSet{{ID: "custom", Name: "Custom", URL: "https://example.com/custom.srs"}}
	s.Rules = []spec.Rule{{ID: "geo", Name: "geo", Enabled: true, Hosts: []string{"ruleset:custom"}, Network: "any", Action: "block"}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	start := func(context.Context, spec.XrayBridgeConfig, []spec.ParsedNode, bool) (*omhybridge.Process, map[string]omhybridge.Endpoint, error) {
		t.Error("OMHY started before rule-set preflight")
		return nil, nil, nil
	}
	h := NewWithRuleSets(t.TempDir())
	if _, _, err := h.prepareOptions(t.Context(), s, bridgeStarters{omhy: start}); err == nil || !strings.Contains(err.Error(), "规则集") {
		t.Fatalf("expected rule-set error, got %v", err)
	}
}
