package compile

import (
	"context"
	"testing"

	include "ferry/internal/core/boxinclude"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing/service"
)

func TestCompileLocalAndDomainDNSWithBootstrap(t *testing.T) {
	s := fixture()
	s.DNS.Remote = "https://dns.google/dns-query"
	s.DNS.Direct = "local"
	options, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("sing-box rejected local/domain DNS: %v", err)
	}
	_ = instance.Close()
}
