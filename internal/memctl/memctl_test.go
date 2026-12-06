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
	Reclaim()

	ConfigureGUI()
	ReclaimAsync()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		StartBackgroundTrimmer(ctx, 20*time.Millisecond)
		close(done)
	}()
	time.Sleep(35 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("StartBackgroundTrimmer did not exit promptly on context cancel")
	}
}
