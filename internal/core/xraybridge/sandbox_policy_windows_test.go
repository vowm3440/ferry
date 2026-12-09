//go:build windows

package xraybridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"ferry/internal/spec"
	"golang.org/x/sys/windows"
)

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
			_, err := launcher.launch("test-only.exe", nil, tc.service)
			if !errors.Is(err, want) {
				t.Fatalf("launch returned %v", err)
			}
		})
	}
}

func TestStartPinsXrayImageThroughProcessCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test-only.exe")
	body := []byte("inert test bytes")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(body)
	old := launcher
	t.Cleanup(func() { launcher = old })
	started := false
	launcher.start = func(cmd *exec.Cmd) error {
		started = true
		if f, err := os.OpenFile(cmd.Path, os.O_WRONLY, 0); err == nil {
			f.Close()
			t.Fatal("Xray path writable at Start")
		}
		if err := os.Rename(cmd.Path, cmd.Path+".other"); err == nil {
			t.Fatal("Xray path movable at Start")
		}
		return errors.New("fixture stops at process creation")
	}
	cfg := spec.XrayBridgeConfig{Enabled: true, BinaryPath: path, SHA256: hex.EncodeToString(hash[:])}
	nodes := []spec.Node{{ID: "fixture", Outbound: json.RawMessage(`{"type":"vless","server":"example.com","server_port":443,"transport":{"type":"xhttp"}}`)}}
	if _, _, err := Start(context.Background(), cfg, nodes, false); err == nil || !started {
		t.Fatalf("test process entry not reached: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("launch error leaked the image lock: %v", err)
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
	if _, err := launch.launch(exe, nil, false); !errors.Is(err, want) {
		t.Fatalf("attachment error: %v", err)
	}
	defer windows.CloseHandle(observed)
	state, err := windows.WaitForSingleObject(observed, 0)
	if err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatalf("suspended child still alive: %v %v", state, err)
	}
}
