package host

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"ferry/internal/safefetch"
)

func TestFailedModeChangeReconcilesBeforeResumingDownloads(t *testing.T) {
	for _, actual := range []string{"rule", "global", "direct", "unreadable"} {
		t.Run(actual, func(t *testing.T) {
			h, _ := newStalledSubscription(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/configs" || r.Method != "GET" || actual == "unreadable" {
					w.WriteHeader(503)
					return
				}
				fmt.Fprintf(w, `{"mode":%q}`, actual)
			}))
			if err := h.SetMode(t.Context(), "direct"); err == nil {
				t.Fatal("expected PATCH failure")
			}
			_, lease, err := h.acquireSubscription()
			want := actual == "rule" || actual == "global"
			if lease != nil {
				h.releaseSubscription(lease)
			}
			if (err == nil) != want {
				t.Fatalf("admission did not match verified mode %s: %v", actual, err)
			}
			if actual != "unreadable" && h.Status().Mode != actual {
				t.Fatal("verified mode was not restored")
			}
		})
	}
}

func TestOriginDeadlinePrecedesGUIDownloadDeadline(t *testing.T) {
	h, leaf := newStalledSubscription(t, nil)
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
