package boxinclude

import (
	"context"
	"net"

	"ferry/internal/safefetch"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/urltest"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

type ProbeResolvers struct{ Remote, Bootstrap string }
type resolverKey struct{}
type forwardingTraffic struct{}

func WithProbeResolvers(ctx context.Context, r ProbeResolvers) context.Context {
	return context.WithValue(ctx, resolverKey{}, r)
}

func (r ProbeResolvers) ProxyEndpoint(leaf adapter.Outbound) (safefetch.Endpoint, error) {
	if leaf == nil || leaf.Type() == C.TypeDirect {
		return safefetch.Endpoint{}, safefetch.ErrPolicy
	}
	return r.probeEndpoint(leaf)
}

func (r ProbeResolvers) probeEndpoint(leaf adapter.Outbound) (safefetch.Endpoint, error) {
	if leaf == nil {
		return safefetch.Endpoint{}, safefetch.ErrPolicy
	}
	// Only destination-aware dials can bind an origin to its verified IP.
	// ShadowTLS is a transport detour and ignores its destination argument.
	switch leaf.Type() {
	case C.TypeDirect, C.TypeSOCKS, C.TypeHTTP, C.TypeShadowsocks, C.TypeTrojan, C.TypeVLESS, C.TypeVMess,
		C.TypeHysteria2, C.TypeTUIC, C.TypeAnyTLS, C.TypeSnell, C.TypeWireGuard:
	default:
		return safefetch.Endpoint{}, safefetch.ErrPolicy
	}
	return safefetch.RemoteEndpoint(r.Remote, r.Bootstrap, func(ctx context.Context, n, addr string) (net.Conn, error) {
		return leaf.DialContext(ctx, n, M.ParseSocksaddr(addr))
	})
}

func SelectedLeaf(out adapter.Outbound) adapter.Outbound {
	for depth := 0; out != nil && depth <= 16; depth++ {
		g, group := out.(adapter.OutboundGroup)
		if !group {
			return out
		}
		out = g.Selected("tcp")
	}
	return nil
}

type endpointFor func(adapter.Outbound) (safefetch.Endpoint, error)
type probeLeaf struct {
	adapter.Outbound
	endpoint endpointFor
}

// sing-box 1.14 probes via the member's DialContext. This view is private to
// URLTest; normal routed traffic enters through publicURLTest.DialContext.
func (p *probeLeaf) DialContext(ctx context.Context, network string, dst M.Socksaddr) (net.Conn, error) {
	if ctx.Value(forwardingTraffic{}) == true {
		return p.Outbound.DialContext(ctx, network, dst)
	}
	e, err := p.endpoint(p.Outbound)
	if err != nil {
		return nil, err
	}
	return e.DialPublic(ctx, network, dst.String())
}

func (p *probeLeaf) MultiplexEnabled() bool {
	m, ok := p.Outbound.(adapter.OutboundWithMultiplex)
	return ok && m.MultiplexEnabled()
}

// Fallback probes go through the same bound leaf dial as native URLTest.
func (r ProbeResolvers) Probe(ctx context.Context, out adapter.Outbound, target string) bool {
	leaf := SelectedLeaf(out)
	if leaf == nil || !safefetch.ValidProbeURL(target) {
		return false
	}
	_, err := urltest.URLTest(ctx, target, &probeLeaf{leaf, r.probeEndpoint})
	return err == nil
}

type probeMembers struct {
	adapter.OutboundManager
	endpoint endpointFor
}

func (m *probeMembers) Outbound(tag string) (adapter.Outbound, bool) {
	out, ok := m.OutboundManager.Outbound(tag)
	if !ok || out == nil {
		return nil, false
	}
	switch n := out.(type) {
	case *publicURLTest:
		// sing-box recognizes concrete nested groups and uses their own URL,
		// interval and history. Their child leaves already have guarded dials.
		return n.nativeGroup, true
	case adapter.OutboundGroup:
		return n, true
	default:
		return &probeLeaf{out, m.endpoint}, true
	}
}

type nativeGroup = group.URLTest
type publicURLTest struct {
	*nativeGroup
	members adapter.OutboundManager
}

func (g *publicURLTest) Selected(network string) adapter.Outbound {
	out := g.nativeGroup.Selected(network)
	if out == nil {
		return nil
	}
	actual, _ := g.members.Outbound(out.Tag())
	return actual
}

func (g *publicURLTest) DialContext(ctx context.Context, network string, dst M.Socksaddr) (net.Conn, error) {
	return g.nativeGroup.DialContext(context.WithValue(ctx, forwardingTraffic{}, true), network, dst)
}

func newPublicURLTest(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, opts option.URLTestOutboundOptions) (adapter.Outbound, error) {
	if opts.URL != "" && !safefetch.ValidProbeURL(opts.URL) {
		return nil, safefetch.ErrPolicy
	}
	resolvers, _ := ctx.Value(resolverKey{}).(ProbeResolvers)
	members := service.FromContext[adapter.OutboundManager](ctx)
	view := &probeMembers{members, resolvers.probeEndpoint}
	ctx = service.ContextWith[adapter.OutboundManager](service.ExtendContext(ctx), view)
	native, err := group.NewURLTest(ctx, router, logger, tag, opts)
	if err != nil {
		return nil, err
	}
	return &publicURLTest{native.(*group.URLTest), members}, nil
}

func registerPublicURLTest(registry *outbound.Registry) {
	outbound.Register[option.URLTestOutboundOptions](registry, C.TypeURLTest, newPublicURLTest)
}

var _ adapter.URLTestGroup = (*publicURLTest)(nil)
