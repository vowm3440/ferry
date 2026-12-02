package app

import (
	"context"
	"testing"

	"ferry/internal/ipc"
)

func TestV070LeakInspectorDetectsSafeWarnAndIPv4Leak(t *testing.T) {
	origProber := leakProberFn
	t.Cleanup(func() { leakProberFn = origProber })

	ctx := context.Background()
	remote := &remoteFixture{state: ipc.State{Status: "running"}}
	sess := NewSession(remote)
	sess.config.Mode = "rule"
	sess.config.Inbound.Tun.Enabled = true
	sess.config.DNS.Strategy = "ipv4_only"
	sess.config.Route.BlockWebRTC = true

	// Case 1: Clean proxy isolation + dual-stack IPv6 shield + WebRTC block -> overall "safe".
	leakProberFn = func(_ context.Context, _ string) (LeakEndpointResult, LeakEndpointResult, LeakEndpointResult, LeakEndpointResult) {
		return LeakEndpointResult{OK: true, IP: "114.114.114.114", Country: "CN"},
			LeakEndpointResult{OK: true, IP: "198.51.100.77", Country: "US"},
			LeakEndpointResult{OK: true, IP: "240e::1"},
			LeakEndpointResult{Error: "no v6"}
	}
	report, err := sess.System().InspectLeaks(ctx)
	if err != nil {
		t.Fatalf("InspectLeaks safe case: %v", err)
	}
	if report.Overall != "safe" || !report.CoreRunning || report.ProxyIPv4.IP != "198.51.100.77" {
		t.Fatalf("expected safe report, got %+v", report)
	}

	// Case 2: Proxy IP matches direct IP -> overall "leak".
	leakProberFn = func(_ context.Context, _ string) (LeakEndpointResult, LeakEndpointResult, LeakEndpointResult, LeakEndpointResult) {
		return LeakEndpointResult{OK: true, IP: "114.114.114.114", Country: "CN"},
			LeakEndpointResult{OK: true, IP: "114.114.114.114", Country: "CN"},
			LeakEndpointResult{Error: "no v6"},
			LeakEndpointResult{Error: "no v6"}
	}
	report2, err := sess.System().InspectLeaks(ctx)
	if err != nil {
		t.Fatalf("InspectLeaks leak case: %v", err)
	}
	if report2.Overall != "leak" {
		t.Fatalf("expected leak verdict when proxy IP == direct IP, got %+v", report2)
	}

	// Verify DefaultFakeIPFilter returns non-empty curated list.
	if list := sess.System().DefaultFakeIPFilter(ctx); len(list) < 10 {
		t.Fatalf("expected curated DefaultFakeIPFilter, got %+v", list)
	}
}
