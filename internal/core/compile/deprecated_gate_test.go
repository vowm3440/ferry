package compile

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"

	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/experimental/deprecated"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

type recordingDeprecatedManager struct {
	mu    sync.Mutex
	notes []deprecated.Note
}

func (m *recordingDeprecatedManager) ReportDeprecated(feature deprecated.Note) {
	m.mu.Lock()
	m.notes = append(m.notes, feature)
	m.mu.Unlock()
}

func TestSingBox114ZeroDeprecationWarningsOnCompileAndNew(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{
		{
			ID:       "n1",
			Tag:      "TestNode",
			Outbound: json.RawMessage(`{"type":"socks","server":"proxy.example.com","server_port":1080,"version":"5","domain_strategy":"prefer_ipv4"}`),
		},
		{
			ID:       "n-stls",
			Tag:      "ShadowTLS-v3",
			Outbound: json.RawMessage(`{"type":"shadowtls","server":"stls.example.com","server_port":443,"version":3,"password":"secret","tls":{"enabled":true,"server_name":"www.bing.com"}}`),
		},
		{
			ID:       "n-snell",
			Tag:      "Snell-v4",
			Outbound: json.RawMessage(`{"type":"snell","server":"snell.example.com","server_port":8443,"version":4,"psk":"snell-psk-secret","obfs_mode":"http","obfs_host":"bing.com"}`),
		},
	}
	s.DNS.Mode = "fakeip"
	s.DNS.Strategy = "ipv4_only"
	s.DNS.Remote = "https://dns.google/dns-query"
	s.DNS.Hosts = []spec.HostEntry{{Domain: "github.com", IPs: []string{"140.82.114.4"}}}
	defaults := spec.DefaultRules()
	s.Rules = []spec.Rule{
		defaults[0],
		{ID: "r-frag", Name: "Frag", Enabled: true, Network: "any", Action: "direct_fragment", Hosts: []string{"github.com"}},
		defaults[1],
	}
	opts, err := Compile(s)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if opts.DNS == nil || opts.DNS.Optimistic == nil || !opts.DNS.Optimistic.Enabled {
		t.Fatalf("expected sing-box 1.14 optimistic DNS cache enabled, got %+v", opts.DNS)
	}
	opts.Experimental = &option.ExperimentalOptions{
		CacheFile: &option.CacheFileOptions{
			Enabled:     true,
			Path:        filepath.Join(t.TempDir(), "cache.db"),
			StoreFakeIP: true,
			StoreDNS:    true,
		},
	}
	mgr := &recordingDeprecatedManager{}
	ctx := service.ExtendContext(include.Context(context.Background()))
	ctx = service.ContextWith[deprecated.Manager](ctx, mgr)
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatalf("box.New: %v", err)
	}
	defer instance.Close()
	if len(mgr.notes) > 0 {
		t.Fatalf("compiled sing-box config triggered deprecated warnings: %+v", mgr.notes)
	}
}
