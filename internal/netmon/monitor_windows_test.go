//go:build windows

package netmon

import (
	"context"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsPowerBroadcastDeliveryAndCallbackReuse(t *testing.T) {
	// 1. Repeated Monitor starts must reuse package-level callbacks without leaking slots.
	var firstIface, firstRoute uintptr
	for i := 0; i < 4; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		ch := Monitor(ctx)
		time.Sleep(30 * time.Millisecond)
		ifaceCb, routeCb := ensureIPCallbacks()
		if ifaceCb == 0 || routeCb == 0 {
			t.Fatal("expected non-zero IP notification callbacks")
		}
		if i == 0 {
			firstIface, firstRoute = ifaceCb, routeCb
		} else if ifaceCb != firstIface || routeCb != firstRoute {
			t.Fatalf("callbacks recreated across Monitor runs: got (%x,%x), want (%x,%x)", ifaceCb, routeCb, firstIface, firstRoute)
		}
		cancel()
		for range ch {
		}
	}

	// 2. Hidden top-level power window must receive WM_POWERBROADCAST and emit ReasonPowerResume.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := Monitor(ctx)

	var target windows.Handle
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		powerEmitMu.RLock()
		for hwnd, sink := range powerSink {
			if sink == ch {
				target = hwnd
				break
			}
		}
		powerEmitMu.RUnlock()
		if target != 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if target == 0 {
		t.Fatal("power monitor window did not register")
	}

	procPostMessageW.Call(uintptr(target), wmPowerBroadcast, pbtApmResumeAutomatic, 0)
	select {
	case ev := <-ch:
		if ev.Reason != ReasonPowerResume {
			t.Fatalf("expected %q event, got %+v", ReasonPowerResume, ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WM_POWERBROADCAST resume event")
	}

	// 3. HasActiveTunAdapter and isFerryTunRow(0, ...) must never panic.
	_ = HasActiveTunAdapter()
	if isFerryTunRow(0, mibIPForwardLuidOffset) {
		t.Fatal("null row must not match FerryTun")
	}
}
