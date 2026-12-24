//go:build windows

package winsvc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func TestServiceShutdownGivesCoreIndependentDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		called := false
		shutdown := func(ctx context.Context) error {
			d, ok := ctx.Deadline()
			if !ok || time.Until(d) != 5*time.Second {
				t.Fatalf("invalid shutdown deadline %v", d)
			}
			<-ctx.Done()
			return ctx.Err()
		}
		stop := func(ctx context.Context) error {
			called = true
			d, ok := ctx.Deadline()
			if !ok || time.Until(d) != 5*time.Second || ctx.Err() != nil {
				t.Fatalf("invalid core deadline %v: %v", d, ctx.Err())
			}
			return nil
		}
		requests := make(chan svc.ChangeRequest, 1)
		requests <- svc.ChangeRequest{Cmd: svc.Stop}
		planned, err := waitControl(requests, nil, nil)
		specific, code := shutdownService(planned, err, shutdown, stop)
		if !called || specific || code != 0 {
			t.Fatalf("called=%v exit=(%v,%d)", called, specific, code)
		}
	})
}

func TestServiceExitCodesDistinguishFailures(t *testing.T) {
	fail := errors.New("failed")
	for _, tc := range []struct {
		serve, shutdown, stop error
		code                  uint32
	}{
		{nil, nil, nil, 0},
		{http.ErrServerClosed, nil, nil, 0},
		{fail, nil, nil, 1},
		{nil, fail, nil, 2},
		{nil, nil, fail, 4},
		{fail, fail, fail, 7},
	} {
		shutdown := func(context.Context) error { return tc.shutdown }
		stop := func(context.Context) error { return tc.stop }
		specific, code := shutdownService(false, tc.serve, shutdown, stop)
		if code != tc.code || specific != (tc.code != 0) {
			t.Fatalf("want %d, got (%v,%d)", tc.code, specific, code)
		}
	}
}

func TestShutdownPanicDoesNotSkipCoreStop(t *testing.T) {
	stopCalled := false
	panicShutdown := func(context.Context) error { panic("private shutdown detail") }
	stop := func(context.Context) error {
		stopCalled = true
		return nil
	}
	specific, code := shutdownService(false, nil, panicShutdown, stop)
	if !stopCalled || !specific || code != shutdownFailed {
		t.Fatalf("shutdown panic skipped core stop or lost failure: stop=%t result=(%t,%d)", stopCalled, specific, code)
	}
}

func TestOnlySCMStopAndShutdownArePlanned(t *testing.T) {
	for _, cmd := range []svc.Cmd{svc.Stop, svc.Shutdown} {
		req := make(chan svc.ChangeRequest, 1)
		req <- svc.ChangeRequest{Cmd: cmd}
		planned, err := waitControl(req, nil, nil)
		if !planned || err != nil {
			t.Fatalf("command %d: planned=%v err=%v", cmd, planned, err)
		}
		fail := func(context.Context) error { return errors.New("cleanup failed") }
		if specific, code := shutdownService(planned, err, fail, fail); specific || code != 0 {
			t.Fatalf("command %d triggered recovery: (%v,%d)", cmd, specific, code)
		}
	}
	fail := errors.New("serve failed")
	errs := make(chan error, 1)
	errs <- fail
	if planned, err := waitControl(nil, nil, errs); planned || !errors.Is(err, fail) {
		t.Fatalf("Serve error lost: %v", err)
	}
	req := make(chan svc.ChangeRequest)
	close(req)
	if planned, err := waitControl(req, nil, nil); planned || err == nil {
		t.Fatalf("unexpected control channel closure: planned=%v err=%v", planned, err)
	}
	close(errs)
	if planned, err := waitControl(nil, nil, errs); planned || err == nil {
		t.Fatalf("unexpected server channel closure: planned=%v err=%v", planned, err)
	}
}

type stoppingService struct {
	status svc.Status
	stop   func() error
}

func (s *stoppingService) Query() (svc.Status, error) { return s.status, nil }

func (s *stoppingService) Control(cmd svc.Cmd) (svc.Status, error) {
	if cmd != svc.Stop || s.status.State != svc.Running {
		return s.status, errors.New("unexpected service control")
	}
	s.status = svc.Status{State: svc.Stopped}
	return s.status, s.stop()
}

func TestStopRegistrationWaitsForProcessExit(t *testing.T) {
	if os.Getenv("FERRY_TEST_STOP_CHILD") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStopRegistrationWaitsForProcessExit$")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "FERRY_TEST_STOP_CHILD=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := cmd.Wait(); err != nil {
			t.Errorf("test process: %v", err)
		}
	}()
	defer stdin.Close()
	s := &stoppingService{svc.Status{State: svc.Running, ProcessId: uint32(cmd.Process.Pid)}, stdin.Close}
	if err := stopRegistration(s); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.WithHandle(func(handle uintptr) {
		state, err := windows.WaitForSingleObject(windows.Handle(handle), 0)
		if err != nil || state != windows.WAIT_OBJECT_0 {
			t.Errorf("SCM reported stopped while process was still alive: %v %v", state, err)
		}
	}); err != nil {
		t.Fatal(err)
	}
}
