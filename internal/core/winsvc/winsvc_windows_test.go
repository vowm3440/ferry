//go:build windows

package winsvc

import (
	"ferry/internal/ipc"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestServiceHTTPIdleTimeoutMatchesIPC(t *testing.T) {
	server := newServiceHTTPServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	if ipc.IPCIdleTimeout != 5*time.Minute {
		t.Fatalf("IPC idle timeout = %s, want 5m", ipc.IPCIdleTimeout)
	}
	if server.IdleTimeout != ipc.IPCIdleTimeout {
		t.Fatalf("service idle timeout = %s, IPC idle timeout = %s", server.IdleTimeout, ipc.IPCIdleTimeout)
	}
}

func TestInvalidStagedBinaryPreservesExisting(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "invalid.exe"), filepath.Join(dir, "current.exe")
	if err := os.WriteFile(src, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := copyFileAtomic(src, dst); err == nil {
		t.Fatal("accepted empty staged core")
	}
	if got, _ := os.ReadFile(dst); string(got) != "previous" {
		t.Fatal("previous core was replaced")
	}
}

func TestStageServiceValidationAndCopyAtomic(t *testing.T) {
	if err := Install("S-1-5-18", `C:\missing\ferry-core.exe`, `C:\missing\Ferry.exe`); err == nil {
		t.Fatal("expected SYSTEM sid to be rejected")
	}
	if err := Install("S-1-5-21-1-2-3-1001", `C:\missing\ferry-core.exe`, `C:\missing\Ferry.exe`); err == nil {
		t.Fatal("expected missing GUI exe to be rejected")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.exe")
	dst := filepath.Join(dir, "dst.exe")
	if err := os.WriteFile(src, []byte("synthetic-core-binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyFileAtomic(src, dst); err != nil {
		t.Fatalf("copyFileAtomic failed: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "synthetic-core-binary" {
		t.Fatalf("copied content mismatch: %q %v", string(got), err)
	}
	if err := copyFileAtomic("relative.exe", dst); err == nil {
		t.Fatal("relative source path must be rejected")
	}
}

func TestRefreshIfInstalledValidation(t *testing.T) {
	if err := RefreshIfInstalled("relative\\ferry-core.exe"); err == nil {
		t.Fatal("relative source path must be rejected")
	}
	missing := filepath.Join(t.TempDir(), "missing-ferry-core.exe")
	if err := RefreshIfInstalled(missing); err == nil {
		t.Fatal("missing source binary must be rejected")
	}
	dir := t.TempDir()
	coreExe := filepath.Join(dir, "ferry-core.exe")
	if err := os.WriteFile(coreExe, []byte("core-binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A missing registration alone makes refresh a no-op. Missing metadata for
	// a registered service must fail before touching its files or running state.
	m := maintenance{action: "refresh-installed-service", core: coreExe}
	paths := fixturePaths(dir)
	if err := m.change(paths, &recoverySCM{}); err != nil {
		t.Fatalf("absent service should be a clean no-op, got %v", err)
	}
	s := &recoverySCM{live: registrationImage{Exists: true, Running: true, StartType: 3, Command: "original"}}
	if err := m.change(paths, s); err == nil || !s.live.Running || s.live.StartType != 3 {
		t.Fatalf("incomplete registration was treated as absent: %+v %v", s, err)
	}
}
