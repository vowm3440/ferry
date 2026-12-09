package memctl

import (
	"context"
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
