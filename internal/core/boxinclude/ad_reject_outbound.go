package boxinclude

import (
	"context"
	"net"
	"syscall"

	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

const adBlockOutboundType = "ferry-adblock-reject"

func registerAdBlockRejectOutbound(registry *outbound.Registry) {
	outbound.Register[option.StubOptions](registry, adBlockOutboundType, newAdBlockRejectOutbound)
}

type adBlockRejectOutbound struct {
	outbound.Adapter
	ctx context.Context
}

func newAdBlockRejectOutbound(ctx context.Context, _ adapter.Router, _ log.ContextLogger, tag string, _ option.StubOptions) (adapter.Outbound, error) {
	return &adBlockRejectOutbound{Adapter: outbound.NewAdapter(adBlockOutboundType, tag, []string{N.NetworkTCP, N.NetworkUDP}, nil), ctx: ctx}, nil
}

func (o *adBlockRejectOutbound) DialContext(ctx context.Context, _ string, destination M.Socksaddr) (net.Conn, error) {
	o.record(ctx, destination)
	return nil, syscall.EPERM
}

func (o *adBlockRejectOutbound) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	o.record(ctx, destination)
	return nil, syscall.EPERM
}

func (o *adBlockRejectOutbound) record(ctx context.Context, destination M.Socksaddr) {
	if adFilterRecorder(ctx) == nil {
		ctx = o.ctx
	}
	recorder := adFilterRecorder(ctx)
	if recorder == nil {
		return
	}
	domain := destination.Fqdn
	if domain == "" {
		domain = destination.AddrString()
	}
	recorder.RecordAdBlock(telemetry.AdBlockEvent{Domain: domain, Layer: "route"})
}
