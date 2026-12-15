package host

import (
	"context"
	"ferry/internal/spec"
	"testing"
	"time"
)

func TestQueuedStopChecksInstanceAfterLifecycleLock(t *testing.T) {
	h := New()
	h.state.Status, h.state.CoreInstanceID = "running", "first"
	h.operation <- struct{}{}
	result := make(chan error, 1)
	go func() { result <- h.StopInstance(context.Background(), "first") }()
	h.mu.Lock()
	h.state.CoreInstanceID = "second"
	h.mu.Unlock()
	<-h.operation
	if err := <-result; err == nil || h.Status().CoreInstanceID != "second" || h.Status().Status != "running" {
		t.Fatal("queued stop affected replacement")
	}
	if err := h.StopInstance(context.Background(), ""); err == nil {
		t.Fatal("missing identity accepted")
	}
	if err := h.StopInstance(context.Background(), "second"); err != nil {
		t.Fatal(err)
	}
	if err := h.StopInstance(context.Background(), "second"); err != nil {
		t.Fatal("could not acknowledge lost stop reply", err)
	}
}

func TestClaimedStartNeverTakesOverRunningInstance(t *testing.T) {
	h := New()
	h.attachRunning(&instance{started: time.Now()}, spec.Default(), spec.Default().StartupDigest())
	original := h.Status().CoreInstanceID
	id, err := h.ReserveStart(context.Background())
	if err != nil || id != "" || h.Status().CoreInstanceID != original {
		t.Fatalf("conditional start returned someone else's instance: %q %v", id, err)
	}
}

func TestCancelledReservationFencesLateStartUnderHostOperationLock(t *testing.T) {
	h := New()
	ctx := context.Background()
	claim, err := h.ReserveStart(ctx)
	if err != nil || claim == "" {
		t.Fatalf("reserve: %q %v", claim, err)
	}
	if err := h.CancelStart(ctx, claim); err != nil {
		t.Fatal(err)
	}
	id, err := h.StartReserved(ctx, spec.Default(), claim)
	if err != nil || id != "" || h.Status().Status != "stopped" {
		t.Fatalf("late start: %q %v", id, err)
	}
}
