//go:build with_quic

package compile

import (
	"context"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing/service"
)

func TestCompileDoQDoH3WithBootstrap(t *testing.T) {
	s := fixture()
	s.DNS.Remote = "https://dns.google/dns-query"
	s.DNS.Direct = "local"
	s.DNS.Servers = []spec.DNSServer{
		{ID: "adguard-doq", Name: "DoQ", Address: "quic://dns.adguard-dns.com", Detour: "proxy"},
		{ID: "ali-h3", Name: "DoH3", Address: "h3://dns.alidns.com/dns-query", Detour: "direct"},
	}
	options, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("sing-box rejected DoQ/DoH3 DNS: %v", err)
	}
	_ = instance.Close()
}
