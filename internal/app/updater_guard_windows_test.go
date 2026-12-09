//go:build windows

package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"ferry/internal/update"
	"ferry/internal/wintrust"
	"golang.org/x/sys/windows"
)

// Test binaries can act as the isolated guard with a fixture key. Production
// only reaches the guard with the compiled-in release public key.
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--test-nsis-update-parent" {
		if err := runFixtureParent(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) == 2 && os.Args[1] == guardMode {
		if err := runUpdateGuard(fixtureGuardKey().Public().(ed25519.PublicKey)); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fixtureGuardKey() ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
}

func guardFixtureManifest(t *testing.T, data []byte) update.Manifest {
	t.Helper()
	sum := sha256.Sum256(data)
	raw, err := json.Marshal(map[string]any{"version": "100.0.0", "channel": "stable", "url": "https://example.com/fixture.exe", "size": len(data), "sha256": hex.EncodeToString(sum[:])})
	if err != nil {
		t.Fatal(err)
	}
	key := fixtureGuardKey()
	m, err := update.VerifyManifest(raw, ed25519.Sign(key, raw), key.Public().(ed25519.PublicKey), "1.0.0", "stable")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestGuardRejectedInstallerLeavesGUIAliveAndCleansCopy(t *testing.T) {
	stage := filepath.Join(t.TempDir(), "updates")
	dir, err := wintrust.PrivateStageDirectory(stage, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	data := []byte("invalid PE fixture")
	m := guardFixtureManifest(t, data)
	path := filepath.Join(stage, stagedFilename(m))
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := lockStagedArtifact(path, m)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ok, err := defaultLaunchUpdate(ctx, file, m)
	if err == nil || ok {
		t.Fatalf("invalid PE returned quit=%v err=%v", ok, err)
	}
	files, _ := os.ReadDir(stage)
	if len(files) != 1 {
		t.Fatalf("guard copy survived failed launch: %v", files)
	}
}

func TestGuardHoldsBenignInstallerThroughExit(t *testing.T) {
	stage := filepath.Join(t.TempDir(), "updates")
	dir, err := wintrust.PrivateStageDirectory(stage, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	// Build an inert local PE. The fixture waits on a marker beside itself
	// and never accepts paths, launches another process or accesses the registry.
	src := filepath.Join(t.TempDir(), "fixture.go")
	const source = `package main
import (
	"os"
	"path/filepath"
	"time"
)
func main() {
	exe, _ := os.Executable()
	finish := filepath.Join(filepath.Dir(exe), "finish")
	for i := 0; i < 500; i++ {
		if _, err := os.Stat(finish); err == nil { return }
		time.Sleep(20*time.Millisecond)
	}
}`
	if err := os.WriteFile(src, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(stage, "Ferry-100.0.0.exe")
	if out, err := exec.Command("go", "build", "-ldflags=-H=windowsgui", "-o", path, src).CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v %s", err, out)
	}
	exerciseGuardLifetime(t, stage, path)
}

func exerciseGuardLifetime(t *testing.T, stage, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := guardFixtureManifest(t, data)
	file, err := lockStagedArtifact(path, m)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ok, err := defaultLaunchUpdate(ctx, file, m)
	file.Close()
	if err != nil || !ok {
		t.Fatalf("guard ACK quit=%v err=%v", ok, err)
	}
	finish := filepath.Join(stage, "finish")
	defer os.WriteFile(finish, nil, 0600)
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Fatal("installer was writable while guard owned launch")
	}
	if err := os.WriteFile(finish, nil, 0600); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(10 * time.Second)
	for time.Now().Before(until) {
		guards, _ := filepath.Glob(filepath.Join(stage, ".ferry-guard-*.exe"))
		if len(guards) == 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("installer exited but guard copy was not cleaned")
}

func TestGuardLaunchFailureAndCanceledHandoffCannotAcknowledge(t *testing.T) {
	for _, input := range []string{"", "G"} {
		var reply bytes.Buffer
		err := guardLaunch("fixture-only", bytes.NewBufferString(input), &reply, func(string) (windows.Handle, error) {
			if input == "" {
				t.Fatal("launch reached before authorization")
			}
			return 0, windows.ERROR_CANCELLED
		})
		if err == nil || reply.String() != "R" {
			t.Fatalf("input=%q reply=%q err=%v", input, reply.String(), err)
		}
	}
}
