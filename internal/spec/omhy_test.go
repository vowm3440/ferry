package spec

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/xraypin"
)

func TestOMHYBridgeDecodeCloneAndStartupDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oh-my-hysteria.exe")
	cfg := XrayBridgeConfig{Enabled: true, BinaryPath: path, SHA256: strings.Repeat("ab", 32)}
	raw, err := json.Marshal(map[string]any{"omhyBridge": cfg})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	clone := s.Clone()
	if clone.OMHYBridge != cfg || clone.XrayBridge.Enabled {
		t.Fatal("bridge options lost or applied to Xray")
	}
	before := s.StartupDigest()
	clone.OMHYBridge.SHA256 = strings.Repeat("cd", 32)
	if before == "" || before == clone.StartupDigest() || s.OMHYBridge != cfg {
		t.Fatal("pin not isolated in startup inputs")
	}
	for _, bad := range []XrayBridgeConfig{
		{Enabled: true, BinaryPath: path}, {Enabled: true, SHA256: cfg.SHA256}, {Enabled: true, BinaryPath: "relative.exe", SHA256: cfg.SHA256},
		{Enabled: true, BinaryPath: "//server/share/omhy.exe", SHA256: cfg.SHA256},
		{Enabled: true, BinaryPath: path, SHA256: strings.ToUpper(cfg.SHA256)},
		{Enabled: true, Disabled: true, BinaryPath: path, SHA256: cfg.SHA256},
		{BinaryPath: "bad\npath"}, {BinaryPath: strings.Repeat("x", 1025)}, {SHA256: strings.Repeat("g", 64)}, {SHA256: strings.Repeat("a", 63)},
	} {
		clone.OMHYBridge = bad
		if clone.Validate() == nil {
			t.Errorf("accepted invalid bridge %#v", bad)
		}
	}
}

func TestOMHYBridgeDisabledAndAutoResolve(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"omhyBridge": XrayBridgeConfig{Disabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := Decode(raw)
	if err != nil {
		t.Fatalf("explicitly disabled bridge rejected: %v", err)
	}
	if !s.OMHYBridge.Disabled || s.OMHYBridge.Enabled {
		t.Fatalf("unexpected disabled bridge decode: %+v", s.OMHYBridge)
	}
	auto := Default()
	if s.StartupDigest() == auto.StartupDigest() {
		t.Fatal("disabled bridge must have distinct StartupDigest from auto default")
	}

	bundledPath := filepath.Join(t.TempDir(), xraypin.BundledOMHYFilename)
	present := func() (string, bool) { return bundledPath, true }
	missing := func() (string, bool) { return "", false }

	// Case 1: Explicitly disabled stays disabled even when bundled binary is present.
	if got, bundled := ResolveOMHYBridgeWith(XrayBridgeConfig{Disabled: true}, present); bundled || got.Enabled || !got.Disabled {
		t.Fatalf("disabled bridge resolved: %+v bundled=%v", got, bundled)
	}
	// Case 2: Custom enabled binary is preserved untouched.
	custom := XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "custom.exe"), SHA256: strings.Repeat("1", 64)}
	if got, bundled := ResolveOMHYBridgeWith(custom, present); bundled || got != custom {
		t.Fatalf("custom bridge overwritten: %+v bundled=%v", got, bundled)
	}
	// Case 3: Default/auto activates bundled binary when present, stays off when missing.
	if got, bundled := ResolveOMHYBridgeWith(XrayBridgeConfig{}, present); !bundled || !got.Enabled || got.BinaryPath != bundledPath || got.SHA256 != xraypin.BundledOMHYSHA256 {
		t.Fatalf("auto default failed to resolve bundled: %+v bundled=%v", got, bundled)
	}
	if got, bundled := ResolveOMHYBridgeWith(XrayBridgeConfig{}, missing); bundled || got.Enabled {
		t.Fatalf("missing bundled resolved: %+v bundled=%v", got, bundled)
	}
	// Case 4: Custom path explicitly left disabled stays disabled.
	pinnedOff := XrayBridgeConfig{BinaryPath: custom.BinaryPath, SHA256: custom.SHA256}
	if got, bundled := ResolveOMHYBridgeWith(pinnedOff, present); bundled || got != pinnedOff {
		t.Fatalf("pinned-off custom bridge overridden by bundled: %+v bundled=%v", got, bundled)
	}
}

func TestBridgedNodesRejectDetour(t *testing.T) {
	for _, fields := range []string{
		`"type":"oh-my-hysteria","password":"secret","tls":{"enabled":true}`,
		`"type":"vless","uuid":"11111111-1111-4111-8111-111111111111","transport":{"type":"xhttp"}`,
		`"type":"vless","uuid":"11111111-1111-4111-8111-111111111111","encryption":"custom"`,
	} {
		s := sample()
		prefix := `{"server":"edge.example","server_port":443,` + fields
		s.Nodes = append(s.Nodes, Node{ID: "bridge", Tag: "Bridge", Outbound: json.RawMessage(prefix + "}")})
		if err := s.Validate(); err != nil {
			t.Errorf("valid node rejected before detour: %v", err)
			continue
		}
		s.Nodes[1].Detour = "n1"
		if s.Validate() == nil {
			t.Error("accepted Node.Detour for " + fields)
		}
		s.Nodes[1].Detour = ""
		s.Nodes[1].Outbound = json.RawMessage(prefix + `,"detour":"n1"}`)
		if s.Validate() == nil {
			t.Error("accepted embedded detour for " + fields)
		}
	}
}
