package netmon

import (
	"context"
	"testing"
	"time"
)

func TestClassifyVirtualAdapterAndPresets(t *testing.T) {
	cases := map[string]string{
		"vEthernet (WSL)":             "WSL",
		"vEthernet (Default Switch)":  "Hyper-V",
		"DockerNAT":                   "Docker",
		"Tailscale Tunnel":            "Tailscale",
		"ZeroTier One [abc]":          "ZeroTier",
		"VMware Network Adapter VM8":  "Virtual",
		"FerryTun":                    "",
		"Intel(R) Wi-Fi 6 AX201":      "",
	}
	for name, want := range cases {
		if got := ClassifyVirtualAdapter(name, ""); got != want {
			t.Errorf("ClassifyVirtualAdapter(%q) = %q, want %q", name, got, want)
		}
	}
	presets := ExcludePresets()
	if len(presets) < 2 || presets[0].ID != "lan" || presets[1].ID != "docker" {
		t.Fatalf("意外的排除预设列表: %+v", presets)
	}
}

func TestFingerprintHashDeterministic(t *testing.T) {
	h1 := ComputeFingerprintHash("CorpWiFi", []string{"10.20.0.0/16", "192.168.1.0/24"}, []string{"10.20.0.1"})
	h2 := ComputeFingerprintHash("CorpWiFi", []string{"192.168.1.0/24", "10.20.0.0/16", "10.20.0.0/16"}, []string{"10.20.0.1"})
	if h1 != h2 {
		t.Fatalf("规范化哈希应一致: %s != %s", h1, h2)
	}
	h3 := ComputeFingerprintHash("HomeWiFi", []string{"192.168.1.0/24"}, []string{"192.168.1.1"})
	if h1 == h3 {
		t.Fatal("不同网络指纹哈希不应相同")
	}
}

func TestWindowsAdaptersFingerprintAndMonitorLifecycle(t *testing.T) {
	// Read-only enumeration should never panic or fail on Windows
	adapters, err := DetectVirtualAdapters()
	if err != nil {
		t.Fatalf("DetectVirtualAdapters failed: %v", err)
	}
	_ = adapters

	fp := CurrentFingerprint()
	if fp.Hash == "" {
		t.Fatal("CurrentFingerprint returned empty hash")
	}

	ctx, cancel := context.WithCancel(context.Background())
	ch := Monitor(ctx)
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			// drain until closed
			for range ch {
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Monitor channel did not close cleanly on context cancel")
	}
}
