package memctl

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemctlConfigureReclaimAndTrimmerLifecycle(t *testing.T) {
	ConfigureCore()
	buf := make([]byte, 4<<20)
	buf[0] = 1
	_ = buf
	trimmed := make(chan struct{}, 8)
	r := reclaimer{trim: func() { trimmed <- struct{}{} }}
	r.reclaim()

	ConfigureGUI()
	r.later(time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.periodic(ctx, 20*time.Millisecond)
		close(done)
	}()
	time.Sleep(35 * time.Millisecond)
	cancel()
	select {
	case <-done:
		if len(trimmed) < 2 {
			t.Fatal("expected immediate and asynchronous reclamation")
		}
	case <-time.After(time.Second):
		t.Fatal("StartBackgroundTrimmer did not exit promptly on context cancel")
	}
}

func TestPeriodicTrimmerAdaptsToActivity(t *testing.T) {
	var active atomic.Bool
	active.Store(true)
	checks := make(chan bool, 4)
	trimmed := make(chan struct{}, 2)
	r := reclaimer{
		active: func() bool {
			value := active.Load()
			checks <- value
			return value
		},
		trim: func() { trimmed <- struct{}{} },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.periodic(ctx, 40*time.Millisecond)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	if got := <-checks; !got {
		t.Fatal("first trimmer check should observe activity")
	}
	select {
	case <-checks:
		t.Fatal("active trimmer did not back off its next check")
	case <-trimmed:
		t.Fatal("trimmer reclaimed during activity")
	case <-time.After(60 * time.Millisecond):
	}
	active.Store(false)
	select {
	case got := <-checks:
		if got {
			t.Fatal("trimmer missed the transition to idle")
		}
	case <-time.After(time.Second):
		t.Fatal("trimmer did not recheck after backing off")
	}
	select {
	case <-trimmed:
	case <-time.After(time.Second):
		t.Fatal("idle trimmer did not reclaim")
	}
	active.Store(true)
	select {
	case got := <-checks:
		if !got {
			t.Fatal("trimmer did not resume activity checks")
		}
	case <-time.After(80 * time.Millisecond):
		t.Fatal("trimmer did not reset cadence after idle")
	}
}

func TestAllocationActivityUsesPerSampleThreshold(t *testing.T) {
	values := []uint64{100, 100 + activeAllocThreshold - 1, 100 + 2*activeAllocThreshold - 1, 100 + 3*activeAllocThreshold - 1}
	index := 0
	check, _ := allocationActivityCheck(func() uint64 {
		value := values[index]
		if index < len(values)-1 {
			index++
		}
		return value
	})
	if check() {
		t.Fatal("below-threshold allocation was marked active")
	}
	if !check() {
		t.Fatal("threshold-sized allocation was not marked active")
	}
	if !check() {
		t.Fatal("large allocation after an active sample was not marked active")
	}
	if check() {
		t.Fatal("unchanged allocation was marked active")
	}
}

func TestPeriodicTrimmerIgnoresStartupAndReclaimAllocations(t *testing.T) {
	var allocated atomic.Uint64
	active, reset := allocationActivityCheck(allocated.Load)
	allocated.Add(activeAllocThreshold)
	trimmed := make(chan struct{}, 2)
	r := reclaimer{
		active:        active,
		resetActivity: reset,
		trim: func() {
			allocated.Add(activeAllocThreshold)
			trimmed <- struct{}{}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.periodic(ctx, 20*time.Millisecond)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for range 2 {
		select {
		case <-trimmed:
		case <-time.After(200 * time.Millisecond):
			t.Fatal("startup or reclaim allocations delayed an idle reclamation")
		}
	}
}
