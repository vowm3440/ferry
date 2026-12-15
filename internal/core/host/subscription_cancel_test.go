package host

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ferry/internal/core/boxinclude"
	"ferry/internal/safefetch"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	"github.com/sagernet/sing/service"
)

type stalledLeaf struct {
	outbound.Adapter
	dialing   chan string
	release   chan struct{}
	ended     chan struct{}
	deadlines chan time.Time
}

func (f *stalledLeaf) DialContext(ctx context.Context, n string, dst M.Socksaddr) (net.Conn, error) {
	deadline, _ := ctx.Deadline()
	f.deadlines <- deadline
	f.dialing <- dst.String()
	select {
	case <-ctx.Done():
	case <-f.release:
	}
	close(f.ended)
	return nil, safefetch.ErrUnavailable
}

func (f *stalledLeaf) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, errors.New("no packets in fixture")
}

func newStalledSubscription(t *testing.T, handler http.Handler) (*Host, *stalledLeaf) {
	t.Helper()
	leaf := &stalledLeaf{outbound.NewAdapter("socks", "node", []string{"tcp"}, nil), make(chan string, 1), make(chan struct{}), make(chan struct{}), make(chan time.Time, 1)}
	t.Cleanup(func() { close(leaf.release) })
	ctx, cancel := context.WithCancel(boxinclude.Context(context.Background()))
	reg := service.FromContext[adapter.OutboundRegistry](ctx).(*outbound.Registry)
	outbound.Register[option.SOCKSOutboundOptions](reg, "socks", func(context.Context, adapter.Router, log.ContextLogger, string, option.SOCKSOutboundOptions) (adapter.Outbound, error) {
		return leaf, nil
	})
	// Construct only a registry with a synthetic outbound. No box starts.
	core, err := box.New(box.Options{Context: ctx, Options: option.Options{Outbounds: []option.Outbound{{Type: "socks", Tag: "node", Options: &option.SOCKSOutboundOptions{}}}}})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if handler == nil {
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	}
	controller := httptest.NewServer(handler)
	t.Cleanup(controller.Close)
	h := New()
	i := &instance{box: core, cancel: cancel, client: controller.Client(), address: strings.TrimPrefix(controller.URL, "http://"),
		nodes: map[string]bool{"node": true}, defaultProxyTag: "node", resolvers: boxinclude.ProbeResolvers{Remote: "https://9.9.9.9/dns-query"}}
	h.attachRunning(i, spec.Default(), spec.Default().StartupDigest())
	t.Cleanup(func() {
		if h.active() != nil {
			_ = i.close()
		}
	})
	return h, leaf
}

func TestCoreTransitionCancelsBlockedSubscription(t *testing.T) {
	for _, change := range []string{"direct", "stop"} {
		t.Run(change, func(t *testing.T) {
			h, leaf := newStalledSubscription(t, nil)
			done := make(chan error, 1)
			go func() {
				b, _, err := h.FetchPublicSubscription(context.Background(), "https://fixture.invalid/feed", "fixture")
				if len(b) != 0 {
					t.Error("published a stale body")
				}
				done <- err
			}()
			select {
			case addr := <-leaf.dialing:
				if addr != "9.9.9.9:443" {
					t.Fatal("unexpected dial")
				}
			case <-time.After(time.Second):
				t.Fatal("fixture never reached resolver")
			}
			transition, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			var err error
			if change == "stop" {
				err = h.Stop(transition)
			} else {
				err = h.SetMode(transition, "direct")
			}
			if err != nil {
				t.Fatalf("transition waited behind network I/O: %v", err)
			}
			select {
			case err = <-done:
				if err == nil || errors.Is(err, safefetch.ErrUnavailable) {
					t.Fatalf("stale fallback allowed: %v", err)
				}
			case <-transition.Done():
				t.Fatal("fetch outlived transition")
			}
			select {
			case <-leaf.ended:
			case <-transition.Done():
				t.Fatal("leaf dial was not cancelled")
			}
		})
	}
}
