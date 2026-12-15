package ipc

import (
	"context"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestRequestSlotFreeDoesNotAllocate(t *testing.T) {
	slots := make(chan struct{}, 1)
	req := httptest.NewRequest("GET", "/", nil)
	n := testing.AllocsPerRun(100, func() {
		if !acquireRequestSlot(slots, req) {
			t.Fatal("free slot rejected")
		}
		<-slots
	})
	if n != 0 {
		t.Fatalf("free slot allocated %g times per request", n)
	}
}

func TestRequestSlotFullWaitsForReleaseCancelOrTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slots := make(chan struct{}, 1)
		slots <- struct{}{}
		ctx, cancel := context.WithCancel(t.Context())
		req := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
		start := time.Now()
		if acquireRequestSlot(slots, req) || time.Since(start) != requestQueueWait {
			t.Fatal("missing queue timeout")
		}
		done := make(chan bool, 1)
		go func() { done <- acquireRequestSlot(slots, req) }()
		synctest.Wait()
		<-slots
		if !<-done || len(slots) != 1 {
			t.Fatal("waiting caller missed released slot")
		}
		go func() { done <- acquireRequestSlot(slots, req) }()
		synctest.Wait()
		cancel()
		if <-done || len(slots) != 1 || time.Since(start) != requestQueueWait {
			t.Fatal("canceled request was admitted or waited for timeout")
		}
	})
}
