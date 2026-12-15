//go:build windows

package auxbridge

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"testing"
	"unsafe"

	"ferry/internal/spec"
	"golang.org/x/sys/windows"
)

func TestServiceChildRunsWithRestrictedTokenAndJobLimits(t *testing.T) {
	restricted, err := IsRestricted(true)
	if err != nil || !restricted {
		t.Fatalf("service policy = %v, %v", restricted, err)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	endpoints, _, err := AllocateEndpoints([]spec.ParsedNode{{ID: "service"}})
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"aux-helper", strconv.Itoa(int(endpoints[0].Port))}
	p, err := Launch(path, args, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if err := p.WaitReady(t.Context(), endpoints); err != nil {
		select {
		case <-p.Done():
			t.Logf("sandbox exit status %#x", p.cmd.ProcessState.ExitCode())
		default:
		}
		t.Fatal(err)
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	if err := verifySandboxToken(token); err != nil {
		t.Fatal(err)
	}
	assertSandboxJob(t, p)
}

func assertSandboxJob(t *testing.T, p *Process) {
	t.Helper()
	var members struct {
		Assigned, Listed uint32
		PID              [4]uintptr
	}
	if err := windows.QueryInformationJobObject(p.sandbox.job, windows.JobObjectBasicProcessIdList, uintptr(unsafe.Pointer(&members)), uint32(unsafe.Sizeof(members)), nil); err != nil {
		t.Fatal(err)
	}
	// Windows may report its console host alongside the actual child.
	if !slices.Contains(members.PID[:members.Listed], uintptr(p.cmd.Process.Pid)) {
		t.Fatalf("child missing from job: %+v", members)
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(p.sandbox.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)), nil); err != nil {
		t.Fatal(err)
	}
	const flags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS | windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
	if limits.BasicLimitInformation.LimitFlags&flags != flags || limits.BasicLimitInformation.ActiveProcessLimit != 1 || limits.ProcessMemoryLimit != 256<<20 {
		t.Fatalf("wrong sandbox job limits: %+v", limits)
	}
	var ui uint32
	if err := windows.QueryInformationJobObject(p.sandbox.job, windows.JobObjectBasicUIRestrictions, uintptr(unsafe.Pointer(&ui)), uint32(unsafe.Sizeof(ui)), nil); err != nil {
		t.Fatal(err)
	}
	if ui != 0xff {
		t.Fatalf("missing UI restrictions: %#x", ui)
	}
}

func TestCloseAllReportsJobTerminationFailureAndStillReleasesHandles(t *testing.T) {
	// An event is a real, closable handle which cannot be terminated as a Job.
	h, err := windows.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &Process{sandbox: &sandboxHandle{job: h}}
	if err := CloseAll([]*Process{p}); err == nil || p.sandbox.job != 0 || p.Close() == nil {
		t.Fatalf("lost Job cleanup result: %v", err)
	}
}

func TestSandboxPolicyErrorsStopBeforeStartingChild(t *testing.T) {
	want := errors.New("fixture token failure")
	tests := []struct {
		name            string
		service, system bool
		failure         string
	}{
		{"user identity unavailable", false, false, "identity"},
		{"service token creation failed", true, false, "create"},
		{"system token creation failed", false, true, "create"},
		{"service integrity verification failed", true, false, "verify"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ops := sandboxIdentityOps{
				system: func() (bool, error) {
					if tc.failure == "identity" {
						return false, want
					}
					return tc.system, nil
				},
				create: func() (windows.Token, error) {
					if tc.failure == "create" {
						return 0, want
					}
					return createLowIntegrityRestrictedToken()
				},
				verify: func(windows.Token) error { return want },
			}
			launcher := sandboxLauncher{
				configure: func(cmd *exec.Cmd, path string, cfg []byte, service bool) error {
					return configureWithIdentity(cmd, path, cfg, service, ops)
				},
				start: func(*exec.Cmd) error { t.Fatal("child start reached after token failure"); return nil },
			}
			_, err := launcher.launch("test-only.exe", nil, nil, tc.service)
			if !errors.Is(err, want) {
				t.Fatalf("launch returned %v", err)
			}
		})
	}
}

func TestSandboxVerifiesRestrictionAndLowIntegrity(t *testing.T) {
	token, err := createLowIntegrityRestrictedToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	if err := verifySandboxToken(token); err != nil {
		t.Fatal(err)
	}
	if err := verifySandboxToken(windows.GetCurrentProcessToken()); err == nil {
		t.Fatal("ordinary process token accepted")
	}
}

func TestSandboxReapsItsSuspendedChildWhenJobAttachmentFails(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("fixture job attachment failure")
	var observed windows.Handle
	launch := sandboxLauncher{
		configure: configureSandboxCmd,
		start: func(cmd *exec.Cmd) error {
			if err := cmd.Start(); err != nil {
				return err
			}
			observed, err = windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
			if err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
			return err
		},
		attach: func(int) (*sandboxHandle, error) { return nil, want },
	}
	if _, err := launch.launch(exe, nil, nil, false); !errors.Is(err, want) {
		t.Fatalf("attachment error: %v", err)
	}
	defer windows.CloseHandle(observed)
	state, err := windows.WaitForSingleObject(observed, 0)
	if err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("suspended child still alive: %v %v", state, err)
	}
}
