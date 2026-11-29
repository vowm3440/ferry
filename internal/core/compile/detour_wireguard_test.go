//go:build with_wireguard

package compile

import (
	"context"
	"encoding/json"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing/service"
)

func TestCompileWireGuardDetour(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{
		{
			ID: "n-relay", Tag: "Relay",
			Outbound: json.RawMessage(`{"type":"socks","server":"127.0.0.1","server_port":1080,"version":"5"}`),
		},
		{
			ID: "n-wg", Tag: "WGExit", Detour: "n-relay",
			Outbound: json.RawMessage(`{"type":"wireguard","server":"198.51.100.1","server_port":51820,"local_address":["10.0.0.2/32"],"private_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=","peer_public_key":"BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB="}`),
		},
	}
	opts, err := Compile(s)
	if err != nil {
		t.Fatalf("WireGuard 链式编译失败: %v", err)
	}
	ctx, cancel := context.WithCancel(service.ExtendContext(include.Context(context.Background())))
	defer cancel()
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatalf("sing-box box.New 拒绝了 WireGuard detour 编译结果: %v", err)
	}
	_ = instance.Close()
}
