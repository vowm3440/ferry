//go:build windows

package ipc

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestMaintenanceHelperCrashIsNotResolvedFailure(t *testing.T) {
	for _, tc := range []struct {
		code        uint32
		ok, unknown bool
	}{{0, true, false}, {1, false, false}, {ServiceOutcomeUnknownExit, false, true}, {0xc0000005, false, true}} {
		err := helperExitError(tc.code)
		if (err == nil) != tc.ok || errors.Is(err, ErrServiceOutcomeUnknown) != tc.unknown {
			t.Fatalf("exit %d yielded %v", tc.code, err)
		}
	}
}

func TestBoundedHelperWaitFencesUnsettledOutcome(t *testing.T) {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(event)
	start := time.Now()
	if err := waitElevatedExitWithin(event, 20*time.Millisecond); !errors.Is(err, ErrServiceOutcomeUnknown) {
		t.Fatalf("unsettled helper returned %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("helper wait exceeded its bound")
	}
}

func TestCoordinatedExitNeedsExplicitMatchingTerminalDecision(t *testing.T) {
	for _, commit := range []bool{false, true} {
		id, err := GenerateServiceToken()
		if err != nil {
			t.Fatal(err)
		}
		gui, err := maintenanceEvents(id, true)
		if err != nil {
			t.Fatal(err)
		}
		defer gui.Close()
		child, err := OpenMaintenanceSignals(id)
		if err != nil {
			t.Fatal(err)
		}
		defer child.Close()
		decision, contrary := helperExitError(1), helperExitError(0)
		if commit {
			decision, contrary = contrary, decision
		}
		if !errors.Is(gui.confirmExit(decision), ErrServiceOutcomeUnknown) {
			t.Fatal("raw process exit was mistaken for a settled service")
		}
		if got := child.ReportOutcome(decision); !errors.Is(got, decision) {
			t.Fatal(got)
		}
		if got := gui.confirmExit(decision); !errors.Is(got, decision) {
			t.Fatal(got)
		}
		if !errors.Is(gui.confirmExit(contrary), ErrServiceOutcomeUnknown) {
			t.Fatal("terminal decision disagreed with process exit")
		}
	}
}
