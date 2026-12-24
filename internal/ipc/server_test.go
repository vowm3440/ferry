package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testBackend struct {
	started bool
	mode    string
	fail    bool
	panic   bool
}

func (b *testBackend) Status() State                                    { return State{Status: "stopped", Mode: b.mode} }
func (b *testBackend) Start(_ context.Context, _ json.RawMessage) error { b.started = true; return nil }
func (b *testBackend) Stop(context.Context) error                       { return nil }
func (b *testBackend) SetMode(_ context.Context, mode string) error {
	if b.panic {
		panic("token=top-secret C:\\private\\config.json")
	}
	if b.fail {
		return errors.New("C:\\secret\\password.json token=secret")
	}
	b.mode = mode
	return nil
}

func TestHandlerRecoversBackendPanicWithRedactedJSON(t *testing.T) {
	token := strings.Repeat("d", 64)
	for name, handler := range map[string]http.Handler{
		"user":    NewHandler(token, &testBackend{panic: true}),
		"service": NewServiceHandler(&testBackend{panic: true}),
	} {
		t.Run(name, func(t *testing.T) {
			w := request(handler, "POST", "/v1/mode", token, `{"mode":"global"}`)
			if w.Code != http.StatusInternalServerError || !json.Valid(w.Body.Bytes()) {
				t.Fatalf("panic response status=%d body=%q", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "top-secret") || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("panic details leaked to IPC client: %s", w.Body.String())
			}
		})
	}
}
func (b *testBackend) SelectNode(context.Context, string, string) error { return nil }
func (b *testBackend) Snapshot(context.Context) (Traffic, error) {
	return Traffic{UpHistory: make([]int64, 60), DownHistory: make([]int64, 60)}, nil
}

func request(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHandlerRejectsUnauthenticatedMutation(t *testing.T) {
	b := &testBackend{}
	h := NewHandler(strings.Repeat("a", 64), b)
	w := request(h, "POST", "/v1/start", "wrong", `{}`)
	if w.Code != http.StatusUnauthorized || b.started {
		t.Fatalf("unauthorized request mutated backend: %d", w.Code)
	}
}

func TestAuthenticatedHandlerQueuesBeyondSixteenActiveRequests(t *testing.T) {
	token := strings.Repeat("a", 64)
	releaseAll := make(chan struct{})
	started := make(chan struct{}, 17)
	handler := authenticated(token, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started <- struct{}{}
		<-releaseAll
		w.WriteHeader(http.StatusNoContent)
	}))
	serve := func() *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		handler.ServeHTTP(recorder, req)
		return recorder
	}
	for i := 0; i < 16; i++ {
		go serve()
	}
	for i := 0; i < 16; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("fewer than 16 concurrent requests entered the handler")
		}
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- serve() }()
	select {
	case got := <-done:
		t.Fatalf("17th request returned immediately with HTTP %d", got.Code)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseAll)
	select {
	case got := <-done:
		if got.Code != http.StatusNoContent {
			t.Fatalf("queued request returned HTTP %d", got.Code)
		}
	case <-time.After(time.Second):
		t.Fatal("queued request did not enter after a slot was released")
	}
}

func TestClientAllowsEightConnectionsPerHost(t *testing.T) {
	client := NewClientWithDialer("", func(context.Context) (net.Conn, error) { return nil, nil })
	defer client.Close()
	if got := client.transport.MaxConnsPerHost; got != 8 {
		t.Fatalf("MaxConnsPerHost = %d, want 8", got)
	}
}

func TestIPCIdleTimeoutsAreFiveMinutes(t *testing.T) {
	if got := newHTTPServer(nil).IdleTimeout; got != 5*time.Minute {
		t.Fatalf("server idle timeout = %s, want 5m", got)
	}
	client := NewClientWithDialer("", func(context.Context) (net.Conn, error) { return nil, nil })
	defer client.Close()
	if got := client.transport.IdleConnTimeout; got != 5*time.Minute {
		t.Fatalf("client idle timeout = %s, want 5m", got)
	}
}

func TestAdmissionQueueHonorsRequestCancellation(t *testing.T) {
	slots := make(chan struct{}, 1)
	slots <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest(http.MethodGet, "/v1/status", nil).WithContext(ctx)
	cancel()
	started := time.Now()
	if acquireRequestSlot(slots, request) {
		t.Fatal("canceled request acquired a busy slot")
	}
	if time.Since(started) > 100*time.Millisecond {
		t.Fatal("canceled request waited for the queue timeout")
	}
}

func TestHandlerStrictBodiesAndLimits(t *testing.T) {
	token := strings.Repeat("a", 64)
	b := &testBackend{}
	h := NewHandler(token, b)
	for _, body := range []string{`{"mode":"global","unknown":true}`, `{"mode":"global"} {}`, `{"mode":5}`, `{"mode":"nonsense"}`, `{"mode":"rule","mode":"global"}`} {
		w := request(h, "POST", "/v1/mode", token, body)
		if w.Code != 400 || b.mode != "" {
			t.Fatalf("accepted invalid mutation %q (%d)", body, w.Code)
		}
	}
	w := request(h, "POST", "/v1/start", token, strings.Repeat(" ", MaxBodySize+1))
	if w.Code != 413 || b.started {
		t.Fatalf("oversized request accepted: %d", w.Code)
	}
}

func TestHandlerRedactsBackendErrors(t *testing.T) {
	token := strings.Repeat("b", 64)
	w := request(NewHandler(token, &testBackend{fail: true}), "POST", "/v1/mode", token, `{"mode":"global"}`)
	if w.Code != 500 || strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), "失败") {
		t.Fatalf("unsafe error: %s", w.Body.String())
	}
}

func TestHandlerRoutesAndJSON(t *testing.T) {
	token := strings.Repeat("c", 64)
	b := &testBackend{}
	h := NewHandler(token, b)
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"GET", "/v1/status", "", 200}, {"GET", "/v1/traffic", "", 200},
		{"POST", "/v1/start", `{}`, 200}, {"POST", "/v1/mode", `{"mode":"global"}`, 200},
		{"POST", "/v1/select", `{"groupId":"g","nodeId":"n"}`, 200},
		{"POST", "/v1/stop", `{}`, 200}, {"GET", "/arbitrary", "", 404},
		{"GET", "/v1/start", "", 405},
	} {
		w := request(h, tc.method, tc.path, token, tc.body)
		if w.Code != tc.code {
			t.Errorf("%s %s: %d %s", tc.method, tc.path, w.Code, w.Body.String())
		}
		if tc.code == 200 && !json.Valid(w.Body.Bytes()) {
			t.Errorf("non-JSON response: %s", w.Body.String())
		}
	}
	if !b.started || b.mode != "global" {
		t.Fatal("valid mutations were not applied")
	}
}
