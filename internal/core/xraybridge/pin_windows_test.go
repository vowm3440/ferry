//go:build windows

package xraybridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/spec"
)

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
	launcher = func(path string, args []string, stdin []byte, service bool) (*Process, error) {
		started = true
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			f.Close()
			t.Fatal("Xray path writable at Start")
		}
		if err := os.Rename(path, path+".other"); err == nil {
			t.Fatal("Xray path movable at Start")
		}
		return nil, errors.New("fixture stops at process creation")
	}
	cfg := spec.XrayBridgeConfig{Enabled: true, BinaryPath: path, SHA256: hex.EncodeToString(hash[:])}
	nodes := xrayNodes(t, "fixture")
	if _, _, err := Start(context.Background(), cfg, nodes, false); err == nil || !started {
		t.Fatalf("test process entry not reached: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("launch error leaked the image lock: %v", err)
	}
}
