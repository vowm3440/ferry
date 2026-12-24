//go:build windows

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Service discovery and every request stay on the fixture server.
func ownershipRouter(t *testing.T, backend Backend, pid *uint32) *Router {
	t.Helper()
	return ownershipHTTPRouter(t, NewServiceHandler(backend), pid)
}

func ownershipHTTPRouter(t *testing.T, handler http.Handler, pid *uint32) *Router {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	r := NewRouter(filepath.Join(t.TempDir(), "ferry-core.exe"))
	r.findService = func() serviceProbe {
		if *pid == 0 {
			return serviceProbe{}
		}
		return fixtureService(ServiceInfo{Installed: true, Running: true, PID: *pid}, InstallPaths{}, ClientAuth{Token: strings.Repeat("a", 64)})
	}
	r.wakeService = func(string) error { t.Fatal("unexpected service wake"); return nil }
	r.dialService = func(uint32, InstallPaths, ClientAuth) (*Client, error) {
		return NewClientWithDialer("", func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
		}), nil
	}
	return r
}

func TestOwnedStopRejectsMismatchedSuccessReply(t *testing.T) {
	b := newFakeSvcBackend()
	mux := NewServiceHandler(b)
	pid := uint32(13)
	r := ownershipHTTPRouter(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/stop" {
			writeJSON(w, 200, instanceIdentity{"wrong"})
			return
		}
		mux.ServeHTTP(w, req)
	}), &pid)
	ctx := context.Background()
	if err := r.Start(ctx, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(ctx); err == nil || !r.svcOwned || !r.svcActive || b.Status().Status != "running" {
		t.Fatal("cleared owner on a different acknowledgement")
	}
}

type lostStopReply struct {
	*fakeSvcBackend
	lost bool
}

func (b *lostStopReply) StopInstance(ctx context.Context, id string) error {
	if err := b.fakeSvcBackend.StopInstance(ctx, id); err != nil {
		return err
	}
	if !b.lost {
		b.lost = true
		return errors.New("lost acknowledgement")
	}
	return nil
}

func TestOwnedStopRequiresAcknowledgementBeforeClearing(t *testing.T) {
	ctx := context.Background()
	b := &lostStopReply{fakeSvcBackend: newFakeSvcBackend()}
	pid := uint32(1)
	r := ownershipRouter(t, b, &pid)
	if err := r.Start(ctx, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(ctx); err == nil || !r.svcOwned || !r.svcActive {
		t.Fatal("an unsuccessful reply cleared the owner")
	}
	if err := r.Stop(ctx); err != nil || r.svcOwned || r.svcActive || b.stops.Load() != 1 {
		t.Fatalf("failed idempotent confirmation %v", err)
	}
}

func TestOwnedStopCanRetryAfterLostService(t *testing.T) {
	ctx := context.Background()
	for _, closeRouter := range []bool{false, true} {
		pid := uint32(77)
		backend := newFakeSvcBackend()
		r := ownershipRouter(t, backend, &pid)
		if err := r.Start(ctx, json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		stop := func() error { return r.Stop(ctx) }
		if closeRouter {
			stop = r.Close
		}
		pid = 0
		if r.Exited() {
			t.Fatal("unavailable SCM declared the owned service exited")
		}
		if err := stop(); err == nil {
			t.Fatal("unavailable owned service reported stopped")
		}
		if !r.svcActive || !r.svcOwned {
			t.Fatal("lost ownership before stop was confirmed")
		}
		pid = 77
		if err := stop(); err != nil {
			t.Fatal(err)
		}
		if backend.stops.Load() != 1 || r.svcActive || r.svcOwned {
			t.Fatal("retry did not settle original owner")
		}
	}
}

func TestOwnedStopRefusesReplacement(t *testing.T) {
	ctx := context.Background()
	for _, newPID := range []uint32{77, 88} {
		pid := uint32(77)
		b := newFakeSvcBackend()
		r := ownershipRouter(t, b, &pid)
		if err := r.Start(ctx, json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		_ = b.Stop(ctx)
		_ = b.Start(ctx, json.RawMessage(`{}`))
		pid = newPID
		_, _ = r.Status(ctx)
		if err := r.Stop(ctx); err == nil || b.Status().Status != "running" {
			t.Fatal("old owner stopped the replacement")
		}
		if err := r.Close(); err == nil || b.Status().Status != "running" {
			t.Fatal("close stopped the replacement")
		}
	}
}

func TestTransactionalStartRefusesExistingCoreWithoutClaimingRollback(t *testing.T) {
	ctx := context.Background()
	pid := uint32(91)
	b := newFakeSvcBackend()
	if err := b.Start(ctx, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	before := b.Status().CoreInstanceID
	r := ownershipRouter(t, b, &pid)
	if err := r.StartInMode(ctx, json.RawMessage(`{}`), true); err == nil {
		t.Error("transaction claimed an already running service core")
	}
	if err := r.StopStarted(ctx); err != nil {
		t.Fatal(err)
	}
	if after := b.Status().CoreInstanceID; after != before || b.stops.Load() != 0 {
		t.Fatalf("rollback changed foreign instance %q to %q", before, after)
	}
}

func TestTransactionalStartLostReplyCanStopOnlyItsOwnCore(t *testing.T) {
	for _, replace := range []bool{false, true} {
		ctx := context.Background()
		b := newFakeSvcBackend()
		pid := uint32(214)
		mux := NewServiceHandler(b)
		router := ownershipHTTPRouter(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/v1/start-if-idle") {
				// The host accepted the start, but the reply could not be decoded.
				mux.ServeHTTP(httptest.NewRecorder(), req)
				writeJSON(w, 200, []int{1})
				return
			}
			mux.ServeHTTP(w, req)
		}), &pid)
		if err := router.StartInMode(ctx, json.RawMessage(`{}`), true); err == nil || b.Status().Status != "running" {
			t.Fatalf("did not lose an actual start reply: %v", err)
		}
		if replace {
			_ = b.Stop(ctx)
			_ = b.Start(ctx, json.RawMessage(`{}`))
		}
		if err := router.StopStarted(ctx); err != nil {
			t.Fatal("could not settle the specific start claim", err)
		}
		if running := b.Status().Status == "running"; running != replace {
			t.Fatalf("replacement=%v running=%v", replace, running)
		}
	}
}

func TestNormalStartLostReplyCanBeSettledByClose(t *testing.T) {
	ctx := context.Background()
	b := newFakeSvcBackend()
	pid := uint32(214)
	mux := NewServiceHandler(b)
	r := ownershipHTTPRouter(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/start-instance" || strings.HasPrefix(req.URL.Path, "/v1/start-if-idle/") {
			mux.ServeHTTP(httptest.NewRecorder(), req)
			writeJSON(w, 200, []int{1})
			return
		}
		mux.ServeHTTP(w, req)
	}), &pid)
	if err := r.Start(ctx, json.RawMessage(`{}`)); err == nil || b.Status().Status != "running" {
		t.Fatalf("expected a lost acknowledgement after service start, err=%v state=%+v", err, b.Status())
	}
	if err := r.Close(); err != nil || b.Status().Status != "stopped" || b.stops.Load() != 1 {
		t.Fatalf("Close did not settle the started instance: err=%v state=%+v stops=%d", err, b.Status(), b.stops.Load())
	}
}

func TestNewStoppedServicePIDRetiresOldOwner(t *testing.T) {
	ctx := context.Background()
	b := newFakeSvcBackend()
	pid := uint32(214)
	r := ownershipRouter(t, b, &pid)
	if err := r.Start(ctx, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := b.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	pid = 215
	state, err := r.Status(ctx)
	if err != nil || state.Status != "stopped" || r.hasServiceOwner() {
		t.Fatalf("new stopped service PID did not retire owner: state=%+v err=%v owner=%t", state, err, r.hasServiceOwner())
	}
	if !r.Exited() {
		t.Fatal("retired service owner did not surface one exit event")
	}
}

func TestRejectedSecondStartCannotRollBackPreviousSuccessfulClaim(t *testing.T) {
	ctx := context.Background()
	b, pid := newFakeSvcBackend(), uint32(49)
	r := ownershipRouter(t, b, &pid)
	cfg := json.RawMessage(`{}`)
	if err := r.StartInMode(ctx, cfg, true); err != nil {
		t.Fatal(err)
	}
	first := b.Status().CoreInstanceID
	if err := r.StartInMode(ctx, cfg, true); err == nil {
		t.Fatal("second transaction took over its predecessor")
	}
	if err := r.StopStarted(ctx); err != nil || b.Status().CoreInstanceID != first {
		t.Fatalf("rollback spent a previous transaction's claim: %v", err)
	}
}

func fixtureService(info ServiceInfo, paths InstallPaths, auth ClientAuth) serviceProbe {
	kind := probeStopped
	if info.Running {
		kind = probeMatched
	}
	return serviceProbe{kind: kind, info: info, paths: paths, auth: auth}
}
