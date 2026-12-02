package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"ferry/internal/spec"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestV080SettingsRoundTripXrayBridgeAndAutoDHCPDNS(t *testing.T) {
	s, _ := emptySession()
	_, nodesSvc, settingsSvc := s.Services()
	sysSvc := s.System()
	ctx := context.Background()

	// Import an XHTTP node and verify Nodes.List tags it with NeedsBridge="xray".
	subsSvc := s.Subs()
	_, err := subsSvc.AddFromText(ctx, "XHTTP Sub", "vless://11111111-1111-1111-1111-111111111111@cdn.example.com:443?security=tls&type=xhttp&path=%2Fxh&mode=auto#XHTTP-Node")
	if err != nil {
		t.Fatalf("AddFromText xhttp failed: %v", err)
	}
	list, err := nodesSvc.List(ctx)
	if err != nil || len(list.Nodes) != 1 {
		t.Fatalf("Nodes.List failed: len=%d err=%v", len(list.Nodes), err)
	}
	if list.Nodes[0].NeedsBridge != "xray" {
		t.Fatalf("expected NeedsBridge='xray', got %+v", list.Nodes[0])
	}

	// Create a fake xray binary and inspect its SHA-256 without executing it.
	name := "xray"
	if runtime.GOOS == "windows" {
		name = "xray.exe"
	}
	binPath := filepath.Join(t.TempDir(), name)
	content := []byte("mock-xray-core-binary")
	if err := os.WriteFile(binPath, content, 0o600); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	sum := sha256.Sum256(content)
	wantHash := hex.EncodeToString(sum[:])

	info, err := sysSvc.InspectXrayBinary(ctx, binPath)
	if err != nil || !info.Exists || info.SHA256 != wantHash {
		t.Fatalf("InspectXrayBinary failed: info=%+v err=%v", info, err)
	}

	// Enabling XrayBridge without SHA-256 pin must be rejected by Settings.Set.
	cur, err := settingsSvc.Get(ctx)
	if err != nil {
		t.Fatalf("Settings.Get failed: %v", err)
	}
	cur.XrayBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: binPath, SHA256: ""}
	if err := settingsSvc.Set(ctx, cur); err == nil {
		t.Fatal("expected Settings.Set to reject enabled XrayBridge without SHA-256 pin")
	}

	// With valid SHA-256 pin + AutoDHCPDNS enabled, Settings.Set must succeed and round-trip.
	cur.XrayBridge.SHA256 = wantHash
	cur.DNS.AutoDHCPDNS = true
	if err := settingsSvc.Set(ctx, cur); err != nil {
		t.Fatalf("Settings.Set with valid XrayBridge & AutoDHCPDNS failed: %v", err)
	}
	got, err := settingsSvc.Get(ctx)
	if err != nil {
		t.Fatalf("Settings.Get after set failed: %v", err)
	}
	if !got.XrayBridge.Enabled || got.XrayBridge.SHA256 != wantHash || !got.DNS.AutoDHCPDNS {
		t.Fatalf("unexpected v0.8.0 settings round-trip: %+v", got)
	}

	// Live DHCPIntranetInfo must return cleanly without crashing.
	if _, err := sysSvc.DHCPIntranetInfo(ctx); err != nil {
		t.Fatalf("DHCPIntranetInfo failed: %v", err)
	}
}
