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
	corejson "github.com/sagernet/sing/common/json"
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

func (m *recordingDeprecatedManager) assertEmpty(t *testing.T, phase string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.notes) != 0 {
		t.Fatalf("%s triggered deprecated warnings: %+v", phase, m.notes)
	}
}

func TestCompileContextKeepsCallerRegistryIsolated(t *testing.T) {
	mgr := &recordingDeprecatedManager{}
	ctx := service.ContextWith[deprecated.Manager](t.Context(), mgr)
	if _, _, err := CompileContext(ctx, fixture(), nil); err != nil {
		t.Fatal(err)
	}
	if service.FromContext[option.OutboundOptionsRegistry](ctx) != nil {
		t.Fatal("compilation installed its protocol registry in the caller's context")
	}
}

// A clean fixture alone would also pass if compilation lost the reporter.
// Observe it inside the actual protocol decoder without generating a warning.
type checkingRegistry struct{ option.OutboundOptionsRegistry }

func (r checkingRegistry) CreateOptions(kind string) (any, bool) {
	if kind == "socks" {
		return &checkingSOCKSOptions{}, true
	}
	return r.OutboundOptionsRegistry.CreateOptions(kind)
}

type checkingSOCKSOptions struct {
	option.SOCKSOutboundOptions
	manager deprecated.Manager
}

func (o *checkingSOCKSOptions) UnmarshalJSONContext(ctx context.Context, raw []byte) error {
	o.manager = service.FromContext[deprecated.Manager](ctx)
	return corejson.UnmarshalContext(ctx, raw, &o.SOCKSOutboundOptions)
}

func TestCompileContextPassesReporterToProtocolDecoder(t *testing.T) {
	mgr := &recordingDeprecatedManager{}
	ctx := service.ContextWith[deprecated.Manager](include.Context(t.Context()), mgr)
	registry := checkingRegistry{service.FromContext[option.OutboundOptionsRegistry](ctx)}
	ctx = service.ContextWith[option.OutboundOptionsRegistry](ctx, registry)
	opts, _, err := CompileContext(ctx, fixture(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ob, ok := opts.Outbounds[0].Options.(*checkingSOCKSOptions); !ok || ob.manager != mgr {
		t.Fatal("caller deprecation manager did not reach the protocol decoder")
	}
	mgr.assertEmpty(t, "SOCKS decoder")
}

func TestSingBox114ZeroDeprecationWarningsOnCompileAndNew(t *testing.T) {
	s := spec.Default()
	s.Nodes = []spec.Node{
		omhyNode(),
		{
			ID: "n-bridge", Tag: "XHTTP",
			Outbound: json.RawMessage(`{"type":"vless","server":"cdn.example.com","server_port":443,"uuid":"11111111-1111-1111-1111-111111111111","transport":{"type":"xhttp","path":"/xh","mode":"auto"}}`),
		},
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
	s.Inbound.Tun = spec.Tun{Enabled: true, Stack: "mixed", StrictRoute: true, MTU: 1500}
	s.DNS.Remote = "https://dns.google/dns-query"
	s.DNS.Hosts = []spec.HostEntry{{Domain: "github.com", IPs: []string{"140.82.114.4"}}}
	defaults := spec.DefaultRules()
	s.Rules = []spec.Rule{
		defaults[0],
		{ID: "r-frag", Name: "Frag", Enabled: true, Network: "any", Action: "direct_fragment", Hosts: []string{"github.com"}},
		defaults[1],
	}
	opts := checkNoDeprecations(t, s, map[string]BridgeEndpoint{
		"omhy":     {Port: 42346, Username: "om-user", Password: "om-pass"},
		"n-bridge": {Port: 42345, Username: "user", Password: "pass"},
	})
	if om := opts.Outbounds[0]; om.Type != "socks" || om.Tag != "omhy" {
		t.Fatal("missing OMHY bridge in deprecation gate")
	}
	ob := opts.Outbounds[1]
	bridge, ok := ob.Options.(*option.SOCKSOutboundOptions)
	if !ok || ob.Tag != "n-bridge" || ob.Type != "socks" || bridge.Version != "5" || bridge.Server != "127.0.0.1" ||
		bridge.ServerPort != 42345 || bridge.Username != "user" || bridge.Password != "pass" {
		t.Fatal("expected an authenticated loopback SOCKS5 bridge")
	}
}

func checkNoDeprecations(t *testing.T, s spec.RunSpec, bridges map[string]BridgeEndpoint) option.Options {
	t.Helper()
	mgr := &recordingDeprecatedManager{}
	ctx := service.ExtendContext(include.Context(context.Background()))
	ctx = service.ContextWith[deprecated.Manager](ctx, mgr)
	opts, _, err := CompileContext(ctx, s, bridges)
	mgr.assertEmpty(t, "CompileContext")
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
	instance, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatalf("box.New: %v", err)
	}
	_ = instance.Close()
	mgr.assertEmpty(t, "box.New/Close")
	return opts
}
