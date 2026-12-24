package boxinclude

import (
	"context"

	"ferry/internal/telemetry"
	mdns "github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	boxdns "github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
)

const adBlockDNSType = "ferry-adblock-dns"

func registerAdBlockDNSTransport(registry *boxdns.TransportRegistry) {
	boxdns.RegisterTransport[option.StubOptions](registry, adBlockDNSType, newAdBlockDNSTransport)
}

type adBlockDNSTransport struct {
	boxdns.TransportAdapter
	ctx context.Context
}

func newAdBlockDNSTransport(ctx context.Context, _ log.ContextLogger, tag string, _ option.StubOptions) (adapter.DNSTransport, error) {
	return &adBlockDNSTransport{TransportAdapter: boxdns.NewTransportAdapter(adBlockDNSType, tag, nil), ctx: ctx}, nil
}

func (t *adBlockDNSTransport) Start(adapter.StartStage, *adapter.Scope) error { return nil }
func (t *adBlockDNSTransport) Reset()                                         {}

func (t *adBlockDNSTransport) Exchange(ctx context.Context, message *mdns.Msg) (*mdns.Msg, error) {
	response := new(mdns.Msg)
	response.SetReply(message)
	response.Rcode = mdns.RcodeNameError
	if adFilterRecorder(ctx) == nil {
		ctx = t.ctx
	}
	recordAdDNS(ctx, message)
	return response, nil
}

func (t *adBlockDNSTransport) ExchangeAsync(ctx context.Context, message *mdns.Msg, callback func(*mdns.Msg, error)) {
	response, err := t.Exchange(ctx, message)
	callback(response, err)
}

func recordAdDNS(ctx context.Context, message *mdns.Msg) {
	recorder := adFilterRecorder(ctx)
	if recorder == nil || message == nil || len(message.Question) == 0 {
		return
	}
	recorder.RecordAdBlock(telemetryEvent(message.Question[0].Name, "dns"))
}

func telemetryEvent(domain, layer string) telemetry.AdBlockEvent {
	return telemetry.AdBlockEvent{Domain: domain, Layer: layer}
}
