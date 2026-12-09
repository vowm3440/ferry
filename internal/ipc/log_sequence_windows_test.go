//go:build windows

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"ferry/internal/telemetry"
)

func logTestClient(t *testing.T, handler http.Handler) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := NewClientWithDialer("", func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	})
	t.Cleanup(client.Close)
	return client
}

func TestReturningProcessMapsItsOverwrittenWindow(t *testing.T) {
	service := newFakeSvcBackend()
	_ = service.Start(t.Context(), nil)
	pid := uint32(21)
	r := ownershipRouter(t, service, &pid)
	var rotated atomic.Bool
	r.process.client = logTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		oldest, high := int64(1), int64(10)
		if rotated.Load() {
			oldest, high = 100, 5099
		}
		var q telemetry.LogPageRequest
		if err := json.NewDecoder(req.Body).Decode(&q); err != nil {
			http.Error(w, "request", 400)
			return
		}
		page := telemetry.LogPage{Source: "process-A", Oldest: oldest, High: high}
		for seq := max(oldest, q.After+1); seq <= high && len(page.Entries) < q.Limit; seq++ {
			page.Entries = append(page.Entries, telemetry.LogEntry{Seq: seq})
		}
		writeJSON(w, 200, page)
	}))
	q := telemetry.LogPageRequest{Limit: 200}
	r.userActive = true
	a, err := r.LogPage(t.Context(), q)
	if err != nil || a.High != 10 {
		t.Fatal(a, err)
	}
	r.userActive = false
	q.After, q.Source = a.High, a.Source
	b, err := r.LogPage(t.Context(), q)
	if err != nil || b.Oldest != 11 || b.High != 11 {
		t.Fatal(b, err)
	}
	r.userActive = true
	rotated.Store(true)
	q.After, q.Source = b.High, b.Source
	c, err := r.LogPage(t.Context(), q)
	if err != nil || c.Oldest != 101 || c.High != 5100 || c.Entries[0].Seq != 101 {
		t.Fatal(c, err)
	}
}

func TestInFlightLogPageChecksSourceAfterIO(t *testing.T) {
	for _, route := range []string{"process", "service", "routed-process"} {
		t.Run(route, func(t *testing.T) {
			start, release := make(chan struct{}), make(chan struct{})
			mux := NewServiceHandler(newFakeSvcBackend())
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				close(start)
				<-release
				mux.ServeHTTP(w, r)
			})
			var reader LogPager
			var replace func()
			if route == "service" {
				pid := uint32(21)
				r := ownershipHTTPRouter(t, handler, &pid)
				reader, replace = r, r.clearCachedService
			} else {
				r := NewRouter("")
				r.userActive = true
				r.process.client = logTestClient(t, handler)
				if route == "process" {
					reader = r.process
				} else {
					reader = r
				}
				replace = func() { r.process.mu.Lock(); r.process.client = nil; r.process.mu.Unlock() }
			}
			done := make(chan error, 1)
			go func() { _, err := reader.LogPage(t.Context(), telemetry.LogPageRequest{Limit: 200}); done <- err }()
			<-start
			replace()
			close(release)
			if err := <-done; !errors.Is(err, errLogSource) {
				t.Fatal("accepted stale transport", err)
			}
		})
	}
}

func TestLogWindowsMapBoundsAndRowsThroughOneOffset(t *testing.T) {
	old, fresh := newFakeSvcBackend(), newFakeSvcBackend()
	for range 5 {
		_ = old.Start(t.Context(), nil)
	}
	for range 7 {
		_ = fresh.Start(t.Context(), nil)
	}
	reader := NewProcess("")
	reader.client = logTestClient(t, NewServiceHandler(old))
	first, err := reader.LogPage(t.Context(), telemetry.LogPageRequest{Limit: 5})
	if err != nil || first.High != 5 {
		t.Fatal(first, err)
	}
	reader.client = logTestClient(t, NewServiceHandler(fresh))
	q := telemetry.LogPageRequest{Source: first.Source, After: 5, Limit: 2}
	second, err := reader.LogPage(t.Context(), q)
	if err != nil || second.Source == first.Source || second.Oldest != 6 || second.High != 12 || len(second.Entries) != 2 || second.Entries[0].Seq != 6 {
		t.Fatal(second, err)
	}
	q.Source, q.After, q.Through = second.Source, 7, second.High
	page, err := reader.LogPage(t.Context(), q)
	if err != nil || page.Oldest != 6 || page.High != 12 || len(page.Entries) != 2 || page.Entries[1].Seq != 9 {
		t.Fatal(page, err)
	}
	// Re-authenticating to the same ring must not assign it a new range.
	reader.client = logTestClient(t, NewServiceHandler(fresh))
	next, err := reader.LogPage(t.Context(), q)
	if err != nil || next.Source != second.Source || next.Entries[0].Seq != 8 {
		t.Fatal(next, err)
	}
}
