package host

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type controllerTransport func(*http.Request) (*http.Response, error)

func (f controllerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func controllerInstance(f controllerTransport) *instance {
	return &instance{address: "localhost", client: &http.Client{Transport: f}, started: time.Now()}
}

func controllerReply(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestConnectionsShareFetchAcrossCallersAndIsolateResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New()
		var calls atomic.Int32
		release := make(chan struct{})
		h.current = controllerInstance(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			if _, ok := r.Context().Deadline(); !ok {
				t.Error("unbounded upstream request")
			}
			select {
			case <-release:
				return controllerReply(200, `{"connections":[{"id":"a","metadata":{"processPath":"app.exe","destinationPort":"80"},"chains":["n1"],"upload":8}]}`)
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})
		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan error, 1)
		go func() { _, err := h.Snapshot(ctx); first <- err }()
		synctest.Wait()
		others := make(chan error, 8)
		for range cap(others) {
			go func() { _, err := h.Connections(t.Context()); others <- err }()
		}
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case err := <-first:
			if err != errCanceled {
				t.Errorf("first waiter: %v", err)
			}
		default:
			t.Error("first waiter blocked after cancellation")
		}
		close(release)
		for range cap(others) {
			if err := <-others; err != nil {
				t.Errorf("other waiter: %v", err)
			}
		}
		for range 2 {
			got, err := h.Snapshot(t.Context())
			if err != nil || len(got.TopApps) != 1 || got.TopApps[0].TotalBytes != 8 {
				t.Fatalf("top apps %v, %v", got.TopApps, err)
			}
			got.TopApps[0].TotalBytes = 0
			list, err := h.Connections(t.Context())
			if err != nil || len(list) != 1 || list[0].OutboundTag != "n1" {
				t.Fatalf("connections %v, %v", list, err)
			}
			list[0].Chain[0] = "mutated"
		}
		if calls.Load() != 1 {
			t.Fatalf("GETs: %d", calls.Load())
		}
		time.Sleep(connectionsCacheTTL)
		if _, err := h.Snapshot(t.Context()); err != nil || calls.Load() != 2 {
			t.Fatalf("cache expiry: %d, %v", calls.Load(), err)
		}
	})
}

func TestCloseConnectionInvalidatesPendingFetch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New()
		var calls atomic.Int32
		release := make(chan struct{})
		h.current = controllerInstance(func(r *http.Request) (*http.Response, error) {
			if r.Method == http.MethodDelete {
				return controllerReply(204, "")
			}
			id := calls.Add(1)
			if id == 1 {
				<-release
			}
			return controllerReply(200, fmt.Sprintf(`{"connections":[{"id":"%d","metadata":{"destinationPort":"80"}}]}`, id))
		})
		stale := make(chan error, 1)
		go func() { _, err := h.Connections(t.Context()); stale <- err }()
		synctest.Wait()
		if err := h.CloseConnection(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		check := func() {
			list, err := h.Connections(t.Context())
			if err != nil || len(list) != 1 || list[0].ID != "2" {
				t.Errorf("stale connections: %v, %v", list, err)
			}
		}
		check()
		close(release)
		synctest.Wait()
		if err := <-stale; err != errCanceled {
			t.Errorf("invalidated flight still returned data: %v", err)
		}
		check()
	})
}

func TestInvalidationCancelsObsoleteControllerRequest(t *testing.T) {
	for _, op := range []string{"close", "detach"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := New()
				upstream := make(chan context.Context, 1)
				h.current = controllerInstance(func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodDelete {
						return controllerReply(http.StatusNoContent, "")
					}
					upstream <- r.Context()
					<-r.Context().Done()
					return nil, r.Context().Err()
				})
				done := make(chan error, 1)
				go func() { _, err := h.Snapshot(t.Context()); done <- err }()
				ctx := <-upstream
				if op == "detach" {
					h.detach()
				} else if err := h.CloseConnection(t.Context(), ""); err != nil {
					t.Fatal(err)
				}
				if ctx.Err() != context.Canceled {
					t.Errorf("invalidated GET still live: %v", ctx.Err())
				}
				if err := <-done; err != errCanceled {
					t.Fatalf("stale waiter got %v", err)
				}
			})
		})
	}
}

func TestConnectionsRetryAfterSharedTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New()
		var calls atomic.Int32
		h.current = controllerInstance(func(r *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			return controllerReply(200, `{"uploadTotal":27}`)
		})
		start := time.Now()
		done := make(chan error, 2)
		for range cap(done) {
			go func() { _, err := h.Connections(t.Context()); done <- err }()
		}
		for range cap(done) {
			if err := <-done; err == nil {
				t.Fatal("controller timeout was lost")
			}
		}
		if time.Since(start) != 3*time.Second || calls.Load() != 1 {
			t.Fatalf("shared timeout took %v and %d GETs", time.Since(start), calls.Load())
		}
		if got, err := h.Snapshot(t.Context()); err != nil || got.TotalUp != 27 || calls.Load() != 2 {
			t.Fatalf("retry got %d bytes, %d GETs, %v", got.TotalUp, calls.Load(), err)
		}
	})
}

func TestLateCloseDoesNotInvalidateReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := New()
		release := make(chan struct{})
		h.current = controllerInstance(func(*http.Request) (*http.Response, error) { <-release; return controllerReply(204, "") })
		go func() {
			if err := h.CloseConnection(t.Context(), ""); err != nil {
				t.Error(err)
			}
		}()
		synctest.Wait()
		h.detach()
		var calls atomic.Int32
		h.current = controllerInstance(func(*http.Request) (*http.Response, error) { calls.Add(1); return controllerReply(200, "{}") })
		if _, err := h.Connections(t.Context()); err != nil {
			t.Fatal(err)
		}
		close(release)
		synctest.Wait()
		if _, err := h.Connections(t.Context()); err != nil || calls.Load() != 1 {
			t.Fatalf("replacement GETs: %d, %v", calls.Load(), err)
		}
	})
}
