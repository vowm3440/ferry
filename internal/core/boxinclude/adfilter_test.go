package boxinclude

import (
	"context"
	"syscall"
	"testing"

	"ferry/internal/telemetry"
	mdns "github.com/miekg/dns"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
)

type adEventRecorder struct{ events []telemetry.AdBlockEvent }

func (r *adEventRecorder) RecordAdBlock(event telemetry.AdBlockEvent) {
	r.events = append(r.events, event)
}

func TestAdBlockTransportsRejectAndRecordEvents(t *testing.T) {
	recorder := &adEventRecorder{}
	ctx := WithAdFilterRecorder(context.Background(), recorder)
	dnsTransport, err := newAdBlockDNSTransport(ctx, nil, "__dns_adblock", option.StubOptions{})
	if err != nil {
		t.Fatal(err)
	}
	query := new(mdns.Msg)
	query.SetQuestion("ads.example.", mdns.TypeA)
	response, err := dnsTransport.Exchange(context.Background(), query)
	if err != nil || response.Rcode != mdns.RcodeNameError {
		t.Fatalf("DNS response=%v err=%v", response, err)
	}
	if len(recorder.events) != 1 || recorder.events[0].Layer != "dns" {
		t.Fatalf("DNS event missing: %+v", recorder.events)
	}

	out, err := newAdBlockRejectOutbound(ctx, nil, nil, "__adblock_reject", option.StubOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = out.DialContext(context.Background(), "tcp", M.ParseSocksaddr("ads.example:443")); err != syscall.EPERM {
		t.Fatalf("route reject error=%v", err)
	}
	if len(recorder.events) != 2 || recorder.events[1].Layer != "route" {
		t.Fatalf("route event missing: %+v", recorder.events)
	}
}
