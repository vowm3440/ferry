//go:build windows

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRouterReadOnlyPollsNeverWakeServiceAndStartDoes(t *testing.T) {
	var wakes atomic.Int32
	var running atomic.Bool
	tok := strings.Repeat("a", 64)
	b := newFakeSvcBackend()
	pipe, stop := serveFakeService(t, tok, b)
	defer stop()

	r := NewRouter(filepath.Join(t.TempDir(), "ferry-core.exe"))
	r.findService = func() (ServiceInfo, InstallPaths, ClientAuth, bool) {
		return ServiceInfo{Installed: true, Running: running.Load(), StartType: "auto", PID: uint32(os.Getpid())},
			InstallPaths{ServiceCorePath: `C:\ProgramData\Ferry\service\ferry-core.exe`},
			ClientAuth{CoreExeSHA256: tok, Token: tok}, true
	}
	r.wakeService = func(string) error {
		wakes.Add(1)
		running.Store(true)
		return nil
	}
	r.dialService = func(expectedPID uint32, _ InstallPaths, auth ClientAuth) (*Client, error) {
		v := &fakeVerifier{allowClient: true, allowServer: true}
		return NewClientWithDialer(auth.Token, func(ctx context.Context) (net.Conn, error) {
			return DialServicePipe(ctx, pipe, expectedPID, v)
		}), nil
	}

	ctx := context.Background()
	_, _ = r.Status(ctx)
	_, _ = r.Snapshot(ctx)
	_ = r.Exited()
	if wakes.Load() != 0 {
		t.Fatalf("read-only polls must not wake service, got %d wakes", wakes.Load())
	}

	// Maintenance lock must block even Start from waking service.
	r.SetMaintenance(true)
	_ = r.Start(ctx, json.RawMessage(`{}`))
	if wakes.Load() != 0 {
		t.Fatalf("maintenance mode must block service wake, got %d", wakes.Load())
	}
	r.SetMaintenance(false)

	if err := r.Start(ctx, json.RawMessage(`{}`)); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if wakes.Load() != 1 {
		t.Fatalf("expected explicit Start to wake service once, got %d", wakes.Load())
	}
}

func TestRouterStatusSyncsActiveFlagForReconnectedService(t *testing.T) {
	tok := strings.Repeat("d", 64)
	b := newFakeSvcBackend()
	_ = b.Start(context.Background(), json.RawMessage(`{}`)) // already running before GUI attached
	pipe, stop := serveFakeService(t, tok, b)
	defer stop()

	r := NewRouter(filepath.Join(t.TempDir(), "ferry-core.exe"))
	r.findService = func() (ServiceInfo, InstallPaths, ClientAuth, bool) {
		return ServiceInfo{Installed: true, Running: true, StartType: "auto", PID: uint32(os.Getpid())},
			InstallPaths{ServiceCorePath: `C:\ProgramData\Ferry\service\ferry-core.exe`},
			ClientAuth{CoreExeSHA256: tok, Token: tok}, true
	}
	r.dialService = func(expectedPID uint32, _ InstallPaths, auth ClientAuth) (*Client, error) {
		v := &fakeVerifier{allowClient: true, allowServer: true}
		return NewClientWithDialer(auth.Token, func(ctx context.Context) (net.Conn, error) {
			return DialServicePipe(ctx, pipe, expectedPID, v)
		}), nil
	}

	st, err := r.Status(context.Background())
	if err != nil || st.Status != "running" {
		t.Fatalf("expected running status, got %+v err=%v", st, err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if b.stops.Load() != 1 {
		t.Fatalf("expected Router.Close to stop reconnected running service, got stops=%d", b.stops.Load())
	}
}

func TestRouterCloseStillStopsServiceAfterTransientSCMDrop(t *testing.T) {
	tok := strings.Repeat("f", 64)
	b := newFakeSvcBackend()
	pipe, stop := serveFakeService(t, tok, b)
	defer stop()

	var scmAvailable atomic.Bool
	scmAvailable.Store(true)
	r := NewRouter(filepath.Join(t.TempDir(), "ferry-core.exe"))
	r.findService = func() (ServiceInfo, InstallPaths, ClientAuth, bool) {
		if !scmAvailable.Load() {
			return ServiceInfo{}, InstallPaths{}, ClientAuth{}, false
		}
		return ServiceInfo{Installed: true, Running: true, StartType: "auto", PID: uint32(os.Getpid())},
			InstallPaths{ServiceCorePath: `C:\ProgramData\Ferry\service\ferry-core.exe`},
			ClientAuth{CoreExeSHA256: tok, Token: tok}, true
	}
	r.dialService = func(expectedPID uint32, _ InstallPaths, auth ClientAuth) (*Client, error) {
		v := &fakeVerifier{allowClient: true, allowServer: true}
		return NewClientWithDialer(auth.Token, func(ctx context.Context) (net.Conn, error) {
			return DialServicePipe(ctx, pipe, expectedPID, v)
		}), nil
	}

	if err := r.Start(context.Background(), json.RawMessage(`{}`)); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	// Simulate transient SCM glitch dropping cached service client during background poll.
	scmAvailable.Store(false)
	_, _ = r.Status(context.Background())
	// SCM recovers before shutdown.
	scmAvailable.Store(true)
	if err := r.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if b.stops.Load() != 1 {
		t.Fatalf("expected Router.Close to stop service after transient SCM drop (avoiding orphan TUN), got stops=%d", b.stops.Load())
	}
}

type userErrBackend struct{ testBackend }

func (userErrBackend) SetMode(context.Context, string) error {
	return NewUserError("离线规则集缺失，请先下载")
}

func TestIPCUserErrorPassthroughAndClientDecoding(t *testing.T) {
	token := strings.Repeat("e", 64)
	srv := httptest.NewServer(NewHandler(token, &userErrBackend{}))
	defer srv.Close()

	client := NewClientWithDialer(token, func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", strings.TrimPrefix(srv.URL, "http://"))
	})
	defer client.Close()

	err := client.SetMode(context.Background(), "global")
	if err == nil || !strings.Contains(err.Error(), "离线规则集缺失") {
		t.Fatalf("expected domain UserError to pass through IPC, got %v", err)
	}
	if errors.Is(err, errors.New("other")) {
		t.Fatal("unreachable")
	}
}

func TestHashFileLockedStableAndDetectsChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.bin")
	if err := os.WriteFile(path, []byte("hello-ferry"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum1, _, rel1, err := HashFileLocked(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = rel1()
	sum2, _, rel2, err := HashFileLocked(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = rel2()
	if sum1 != sum2 {
		t.Fatalf("successive hash mismatch: %s vs %s", sum1, sum2)
	}
	if err := os.WriteFile(path, []byte("hello-ferry-v2-longer"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum3, _, rel3, err := HashFileLocked(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = rel3()
	if sum3 == sum1 {
		t.Fatal("expected updated file to produce new hash")
	}
}
