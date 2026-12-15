package compile_test

import (
	"context"
	"encoding/json"
	include "ferry/internal/core/boxinclude"
	"ferry/internal/core/compile"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/experimental/deprecated"
	corejson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"
	"path/filepath"
	"strings"
	"testing"
)

func TestV100XrayBridgeExemptsProcessFromTunLoopAndRejectsDetour(t *testing.T) {
	s := spec.Default()
	s.Mode = "global"
	s.Inbound.Tun.Enabled = true
	s.XrayBridge = spec.XrayBridgeConfig{
		Enabled:    true,
		BinaryPath: filepath.Join(t.TempDir(), "xray.exe"),
		SHA256:     strings.Repeat("a", 64),
	}
	s.Nodes = []spec.Node{
		{
			ID:       "n-relay",
			Tag:      "Relay",
			Outbound: json.RawMessage(`{"type":"trojan","server":"203.0.113.10","server_port":443,"password":"secret","tls":{"enabled":true,"server_name":"example.com"}}`),
		},
		{
			ID:     "n-xhttp",
			Tag:    "XHTTP-Landing",
			Detour: "n-relay",
			Outbound: json.RawMessage(`{
				"type":"vless",
				"server":"cdn.example.com",
				"server_port":443,
				"uuid":"11111111-1111-1111-1111-111111111111",
				"tls":{"enabled":true,"server_name":"cdn.example.com"},
				"transport":{"type":"xhttp","path":"/xh","mode":"auto"}
			}`),
		},
	}

	if _, err := compile.Compile(s); err == nil {
		t.Fatal("a bridge cannot honor the configured remote detour")
	}
	s.Nodes[1].Detour = ""
	opts, err := compile.CompileWithBridge(s, map[string]compile.BridgeEndpoint{
		"n-xhttp": {Port: 42345, Username: "u1", Password: "p1"},
	})
	if err != nil {
		t.Fatalf("CompileWithBridge failed: %v", err)
	}

	// 1. CompiledRuleMeta must align 1-to-1 with compiled route rules.
	meta := compile.CompiledRuleMeta(s)
	if len(meta) != len(opts.Route.Rules) {
		t.Fatalf("CompiledRuleMeta len=%d != Route.Rules len=%d", len(meta), len(opts.Route.Rules))
	}

	raw, _ := corejson.Marshal(opts)
	text := string(raw)

	// 2. Xray binary process must be routed to __direct BEFORE route clash_mode=global to prevent TUN infinite loop.
	xrayIdx := strings.Index(text, `xray\\.exe`)
	globalIdx := strings.Index(text, `"clash_mode":"global","outbound"`)
	if xrayIdx < 0 || globalIdx < 0 || xrayIdx > globalIdx {
		t.Fatalf("expected Xray process direct bypass rule before clash_mode=global, xrayIdx=%d globalIdx=%d:\n%s", xrayIdx, globalIdx, text)
	}

	// 3. Loopback 127.0.0.1 socks5 bridge outbound must NOT carry remote detour="n-relay".
	if strings.Contains(text, `"detour":"n-relay"`) {
		t.Fatalf("bridged loopback 127.0.0.1 outbound must not dial via remote detour:\n%s", text)
	}

	// 4. Validate with real sing-box box.New (without starting wintun) + zero deprecation warnings.
	sNoTun := s
	sNoTun.Inbound.Tun.Enabled = false
	optsNoTun, err := compile.CompileWithBridge(sNoTun, map[string]compile.BridgeEndpoint{
		"n-xhttp": {Port: 42345, Username: "u1", Password: "p1"},
	})
	if err != nil {
		t.Fatalf("CompileWithBridge no-tun failed: %v", err)
	}
	col := &v080DepCollector{}
	ctx := service.ContextWith[deprecated.Manager](include.Context(context.Background()), col)
	inst, err := box.New(box.Options{Context: ctx, Options: optsNoTun})
	if err != nil {
		t.Fatalf("sing-box box.New rejected v1.0.0 config: %v", err)
	}
	_ = inst.Close()
	if len(col.notes) > 0 {
		t.Fatalf("deprecation warnings: %v", col.notes)
	}
}
