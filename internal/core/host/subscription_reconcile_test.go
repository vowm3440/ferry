package host

import (
	"context"
	"errors"
	"testing"
	"time"

	"ferry/internal/safefetch"
)

func TestFailedModeChangeReconcilesBeforeResumingDownloads(t *testing.T) {
	for _, actual := range []string{"rule", "global", "direct", "unreadable"} {
		t.Run(actual, func(t *testing.T) {
			h, _ := newStalledSubscription(t)
			mode := &testModeController{mode: "rule"}
			mode.set = func(string) { mode.mode = actual }
			h.active().mode = mode
			err := h.SetMode(t.Context(), "direct")
			if (actual == "direct") != (err == nil) {
				t.Fatalf("mode change error for reconciled mode %s: %v", actual, err)
			}
			_, lease, err := h.acquireSubscription()
			wantAdmission := actual != "direct"
			if lease != nil {
				h.releaseSubscription(lease)
			}
			if (err == nil) != wantAdmission {
				t.Fatalf("subscription admission for mode %s: %v", actual, err)
			}
			wantMode := actual
			if actual == "unreadable" {
				wantMode = "rule"
			}
			if h.Status().Mode != wantMode {
				t.Fatalf("runtime mode %q, want %q", h.Status().Mode, wantMode)
			}
		})
	}
}

func TestOriginDeadlinePrecedesGUIDownloadDeadline(t *testing.T) {
	h, leaf := newStalledSubscription(t)
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _, _, err := h.FetchPublicSubscription(ctx, "https://8.8.8.8/feed", "fixture"); done <- err }()
	select {
	case deadline := <-leaf.deadlines:
		if deadline.IsZero() || time.Until(deadline) >= 12*time.Second {
			t.Error("core origin budget does not expire before the GUI attempt")
		}
	case <-time.After(time.Second):
		t.Fatal("fixture did not dial")
	}
	cancel()
	if err := <-done; err == nil || errors.Is(err, safefetch.ErrUnavailable) {
		t.Fatalf("caller cancellation allowed fallback: %v", err)
	}
}
