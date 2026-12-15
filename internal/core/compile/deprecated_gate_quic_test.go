//go:build with_quic

package compile

import (
	"encoding/json"
	"testing"

	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
)

func TestHysteria2ZeroDeprecationWarningsOnCompileAndNew(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{{ID: "n-hy2", Tag: "Hysteria2", Outbound: json.RawMessage(`{
        "type":"hysteria2", "server":"hy.example.com", "server_ports":["20000:30000"],
        "password":"secret", "tls":{"enabled":true,"server_name":"hy.example.com"},
        "bbr_profile":"conservative", "obfs":{"type":"salamander","password":"test-password"}
    }`)}}
	opts := checkNoDeprecations(t, s, nil)
	hy := opts.Outbounds[0].Options.(*option.Hysteria2OutboundOptions)
	if len(hy.ServerPorts) != 1 || hy.BBRProfile != "conservative" || hy.Obfs == nil || hy.Obfs.Type != "salamander" {
		t.Fatalf("missing Hysteria2 options: %+v", hy)
	}
}
