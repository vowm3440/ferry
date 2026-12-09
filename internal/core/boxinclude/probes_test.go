package boxinclude

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
	"github.com/sagernet/sing/service/pause"
)

type fixtureMembers struct {
	adapter.OutboundManager
	byTag map[string]adapter.Outbound
}

func (m *fixtureMembers) Outbound(tag string) (adapter.Outbound, bool) {
	out, ok := m.byTag[tag]
	return out, ok
}

type observedDial struct{ member, target string }
type fixtureLeaf struct {
	outbound.Adapter
	calls chan observedDial
}

func (f *fixtureLeaf) DialContext(_ context.Context, _ string, addr M.Socksaddr) (net.Conn, error) {
	f.calls <- observedDial{f.Tag(), addr.String()}
	return nil, errors.New("fixture has no physical network")
}

func (f *fixtureLeaf) ListenPacket(_ context.Context, addr M.Socksaddr) (net.PacketConn, error) {
	f.calls <- observedDial{f.Tag(), addr.String()}
	return nil, errors.New("fixture has no packet network")
}

func (f *fixtureLeaf) MultiplexEnabled() bool { return f.Type() == "socks" }

type fixtureGroups struct {
	ctx   context.Context
	m     *fixtureMembers
	scope *adapter.Scope
	calls chan observedDial
}

func newFixtureGroups(t *testing.T) *fixtureGroups {
	t.Helper()
	m := &fixtureMembers{byTag: make(map[string]adapter.Outbound)}
	ctx := service.ContextWith[adapter.OutboundManager](context.Background(), m)
	ctx = pause.WithDefaultManager(service.ContextWithPtr(ctx, urltest.NewHistoryStorage()))
	ctx = WithProbeResolvers(ctx, ProbeResolvers{Remote: "https://9.9.9.9/dns-query"})
	scope := adapter.NewScope(ctx, log.NewNOPFactory().NewLogger(""))
	t.Cleanup(func() { _ = scope.Close() })
	f := &fixtureGroups{ctx, m, scope, make(chan observedDial, 32)}
	for _, kind := range []string{"direct", "socks"} {
		m.byTag[kind] = &fixtureLeaf{outbound.NewAdapter(kind, kind, []string{"tcp", "udp"}, nil), f.calls}
	}
	return f
}

func (f *fixtureGroups) group(t *testing.T, kind, tag string, members ...string) adapter.Outbound {
	t.Helper()
	var opts any = &option.URLTestOutboundOptions{Outbounds: members, URL: "https://fixture.invalid/check"}
	if kind == "selector" {
		opts = &option.SelectorOutboundOptions{Outbounds: members}
	}
	out, err := OutboundRegistry().CreateOutbound(f.ctx, nil, log.NewNOPFactory().NewLogger(""), tag, kind, opts)
	if err != nil {
		t.Fatal(err)
	}
	f.m.byTag[tag] = out
	if err = out.(adapter.Lifecycle).Start(adapter.StartStateStart, f.scope); err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *fixtureGroups) next(t *testing.T) observedDial {
	t.Helper()
	select {
	case call := <-f.calls:
		return call
	case <-time.After(3 * time.Second):
		t.Fatal("native probe did not reach the fixture")
	}
	return observedDial{}
}

func TestNativeAutomaticURLTestGuardsNestedAndDirect(t *testing.T) {
	f := newFixtureGroups(t)
	f.group(t, "selector", "nested-selector", "direct")
	f.group(t, "urltest", "nested-auto", "socks")
	outer := f.group(t, "urltest", "outer", "nested-selector", "nested-auto")
	if err := outer.(adapter.Lifecycle).Start(adapter.StartStateStarted, f.scope); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for range 2 {
		call := f.next(t)
		if call.target != "9.9.9.9:443" {
			t.Fatalf("native member dialed an unverified destination: %+v", call)
		}
		seen[call.member] = true
	}
	if !seen["direct"] || !seen["socks"] {
		t.Fatalf("missing nested probe members: %v", seen)
	}
}

func TestFallbackUsesSelectedLeafAndForwardedTrafficKeepsDestination(t *testing.T) {
	f := newFixtureGroups(t)
	selector := f.group(t, "selector", "choose", "socks", "direct")
	r := ProbeResolvers{Remote: "https://9.9.9.9/dns-query"}
	if r.Probe(f.ctx, selector, "https://fixture.invalid/check") {
		t.Fatal("fixture unexpectedly healthy")
	}
	if c := f.next(t); c != (observedDial{"socks", "9.9.9.9:443"}) {
		t.Fatalf("fallback used the wrong destination: %+v", c)
	}
	group := f.group(t, "urltest", "auto", "socks")
	if SelectedLeaf(group) != f.m.byTag["socks"] {
		t.Fatal("selection no longer exposes actual outbound")
	}
	_, _ = group.DialContext(f.ctx, "tcp", M.ParseSocksaddr("normal-traffic.example:8080"))
	if c := f.next(t); c != (observedDial{"socks", "normal-traffic.example:8080"}) {
		t.Fatalf("ordinary traffic changed: %+v", c)
	}
	_, _ = group.ListenPacket(f.ctx, M.ParseSocksaddr("normal-packet.example:53"))
	if c := f.next(t); c != (observedDial{"socks", "normal-packet.example:53"}) {
		t.Fatalf("packet destination changed: %+v", c)
	}
	if mux, ok := group.(adapter.OutboundGroup).Selected("tcp").(adapter.OutboundWithMultiplex); !ok || !mux.MultiplexEnabled() {
		t.Fatal("selected original multiplex capability lost")
	}
}

func TestSubscriptionOnlyAcceptsDestinationAwareProxyLeaves(t *testing.T) {
	f := newFixtureGroups(t)
	r := ProbeResolvers{Remote: "https://9.9.9.9/dns-query"}
	for _, kind := range []string{"direct", "block", "dns", "shadowtls", "unknown"} {
		leaf := &fixtureLeaf{outbound.NewAdapter(kind, "unsafe", []string{"tcp"}, nil), f.calls}
		if _, err := r.ProxyEndpoint(leaf); err == nil {
			t.Fatalf("approved leaf %s", kind)
		}
	}
	if _, err := r.ProxyEndpoint(f.m.byTag["socks"]); err != nil {
		t.Fatal(err)
	}
}
