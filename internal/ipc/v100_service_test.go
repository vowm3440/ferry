//go:build windows

package ipc

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/windows"
)

func TestV100RouterCloseClearsBadPIDCooldownToStopServiceCleanly(t *testing.T) {
	tok := strings.Repeat("b", 64)
	b := newFakeSvcBackend()
	pipe, stop := serveFakeService(t, tok, b)
	defer stop()

	var failDial atomic.Bool
	r := NewRouter(filepath.Join(t.TempDir(), "ferry-core.exe"))
	r.findService = func() (ServiceInfo, InstallPaths, ClientAuth, bool) {
		return ServiceInfo{Installed: true, Running: true, StartType: "auto", PID: uint32(os.Getpid())},
			InstallPaths{ServiceCorePath: `C:\ProgramData\Ferry\service\ferry-core.exe`},
			ClientAuth{CoreExeSHA256: tok, Token: tok}, true
	}
	r.dialService = func(expectedPID uint32, _ InstallPaths, auth ClientAuth) (*Client, error) {
		if failDial.Load() {
			return nil, errors.New("transient pipe busy")
		}
		v := &fakeVerifier{allowClient: true, allowServer: true}
		return NewClientWithDialer(auth.Token, func(ctx context.Context) (net.Conn, error) {
			return DialServicePipe(ctx, pipe, expectedPID, v)
		}), nil
	}

	ctx := context.Background()
	if err := r.Start(ctx, json.RawMessage(`{}`)); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	// Force drop + failed dial so badPID cooldown (3s) is armed right before Quit.
	r.clearCachedService()
	failDial.Store(true)
	_, _ = r.Status(ctx)

	// Pipe is reachable again as app exits within the 3s badPID window.
	failDial.Store(false)
	if err := r.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if b.stops.Load() != 1 {
		t.Fatalf("expected Router.Close to bypass badPID cooldown and stop service, got stops=%d", b.stops.Load())
	}
}

func TestV100ServiceStartTreatsAlreadyRunningAsBenign(t *testing.T) {
	if !isBenignServiceStartErr(windows.ERROR_SERVICE_ALREADY_RUNNING) {
		t.Fatal("expected ERROR_SERVICE_ALREADY_RUNNING to be treated as benign")
	}
	if isBenignServiceStartErr(windows.ERROR_ACCESS_DENIED) {
		t.Fatal("expected ERROR_ACCESS_DENIED not to be benign")
	}
}
