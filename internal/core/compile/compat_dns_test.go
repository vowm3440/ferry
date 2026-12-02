package compile

import (
	"context"
	"encoding/json"
	"testing"

	include "ferry/internal/core/boxinclude"
	box "github.com/sagernet/sing-box"
	corejson "github.com/sagernet/sing/common/json"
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
	raw, _ := corejson.Marshal(options.DNS)
	var dns map[string]any
	_ = json.Unmarshal(raw, &dns)
	servers := dns["servers"].([]any)
	foundEncryptedBootstrap := false
	for _, item := range servers {
		m := item.(map[string]any)
		if m["tag"] == "__dns_bootstrap" {
			if m["type"] != "https" {
				t.Fatalf("expected encrypted DoH __dns_bootstrap, got %v", m)
			}
			foundEncryptedBootstrap = true
		}
	}
	if !foundEncryptedBootstrap {
		t.Fatalf("expected __dns_bootstrap when direct DNS is local, got %v", servers)
	}
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("sing-box rejected local/domain DNS: %v", err)
	}
	_ = instance.Close()
}

func TestCompileDomainRemoteDNSReusesEncryptedIPDirectAsBootstrap(t *testing.T) {
	s := fixture()
	s.DNS.Remote = "https://dns.google/dns-query"
	s.DNS.Direct = "https://223.5.5.5/dns-query"
	options, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	raw, _ := corejson.Marshal(options.DNS)
	var dns map[string]any
	_ = json.Unmarshal(raw, &dns)
	servers := dns["servers"].([]any)
	var remoteResolver any
	for _, item := range servers {
		m := item.(map[string]any)
		if m["tag"] == "__dns_bootstrap" {
			t.Fatalf("should reuse IP-based __dns_direct instead of adding __dns_bootstrap: %v", servers)
		}
		if m["tag"] == "__dns_remote" {
			remoteResolver = m["domain_resolver"]
		}
	}
	if remoteResolver != "__dns_direct" {
		t.Fatalf("expected __dns_remote domain_resolver=__dns_direct, got %v", remoteResolver)
	}
	ctx := service.ExtendContext(include.Context(context.Background()))
	instance, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("sing-box rejected encrypted bootstrap reuse: %v", err)
	}
	_ = instance.Close()
}
