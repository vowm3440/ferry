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
	"strings"
	"testing"
)

type v080DepCollector struct{ notes []string }

func (c *v080DepCollector) ReportDeprecated(feature deprecated.Note) {
	c.notes = append(c.notes, feature.Name)
}

func TestV080XrayBridgeOutboundsWindowsTLSEngineAndAutoDHCPDNS(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{
		{
			ID:  "n-win-tls",
			Tag: "Trojan-WinTLS",
			Outbound: json.RawMessage(`{
				"type":"trojan",
				"server":"203.0.113.5",
				"server_port":443,
				"password":"secret",
				"tls":{"enabled":true,"engine":"windows","server_name":"example.com"}
			}`),
		},
		{
			ID:  "n-xhttp",
			Tag: "VLESS-XHTTP",
			Outbound: json.RawMessage(`{
				"type":"vless",
				"server":"cdn.example.com",
				"server_port":443,
				"uuid":"11111111-1111-1111-1111-111111111111",
				"encryption":"mlkem768x25519plus.native.0rtt.demo",
				"tls":{"enabled":true,"server_name":"cdn.example.com"},
				"transport":{"type":"xhttp","path":"/xh","host":"cdn.example.com","mode":"auto"}
			}`),
		},
	}
	s.DNS.AutoDHCPDNS = true
	s.DNS.DHCPIntranet = []spec.DHCPIntranetRule{
		{Interface: "Ethernet", ServerIP: "10.0.0.53", Suffixes: []string{"corp.internal", "office.lan"}},
	}

	// 1. Without bridge configured, XHTTP node safely compiles as block (never crashes startup).
	optsNoBridge, err := compile.Compile(s)
	if err != nil {
		t.Fatalf("Compile without bridge failed: %v", err)
	}
	rawNoBridge, _ := corejson.Marshal(optsNoBridge)
	if !strings.Contains(string(rawNoBridge), `"type":"block","tag":"n-xhttp"`) {
		t.Fatalf("expected unbridged xhttp node to compile as block:\n%s", string(rawNoBridge))
	}

	// 2. With bridge endpoint, XHTTP node compiles as authenticated loopback socks5.
	optsBridged, err := compile.CompileWithBridge(s, map[string]compile.BridgeEndpoint{
		"n-xhttp": {Port: 41234, Username: "u1", Password: "p1"},
	})
	if err != nil {
		t.Fatalf("CompileWithBridge failed: %v", err)
	}
	rawBridged, _ := corejson.Marshal(optsBridged)
	text := string(rawBridged)
	for _, needle := range []string{
		`"type":"socks","tag":"n-xhttp"`,
		`"server":"127.0.0.1"`,
		`"server_port":41234`,
		`"username":"u1"`,
		`"password":"p1"`,
		`"engine":"windows"`,
		`"tag":"__dns_dhcp_0"`,
		`"server":"10.0.0.53"`,
		`"corp.internal"`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("expected %s in compiled config:\n%s", needle, text)
		}
	}

	// 3. Real sing-box box.New with zero deprecation warnings.
	col := &v080DepCollector{}
	ctx := service.ContextWith[deprecated.Manager](include.Context(context.Background()), col)
	inst, err := box.New(box.Options{Context: ctx, Options: optsBridged})
	if err != nil {
		t.Fatalf("sing-box rejected v0.8.0 config: %v", err)
	}
	_ = inst.Close()
	if len(col.notes) > 0 {
		t.Fatalf("v0.8.0 config triggered sing-box deprecation warnings: %v", col.notes)
	}
}
