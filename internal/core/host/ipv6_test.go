package host

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"ferry/internal/core/compile"
	"ferry/internal/spec"
	"ferry/internal/xraypin"
)

func TestEffectiveSpecGuardsIPv4OnlyTunHosts(t *testing.T) {
	base := spec.Default()
	base.Inbound.Tun.Enabled = true
	base.DNS.Strategy = "prefer_ipv4"

	hNoV6 := New()
	hNoV6.hasIPv6 = func() bool { return false }
	if got := hNoV6.effectiveSpec(base); got.DNS.Strategy != "ipv4_only" {
		t.Fatalf("expected ipv4_only on IPv4-only TUN host, got %q", got.DNS.Strategy)
	}

	explicitV6 := base
	explicitV6.DNS.Strategy = "ipv6_only"
	if got := hNoV6.effectiveSpec(explicitV6); got.DNS.Strategy != "ipv6_only" {
		t.Fatalf("expected explicit ipv6_only preserved, got %q", got.DNS.Strategy)
	}

	hWithV6 := New()
	hWithV6.hasIPv6 = func() bool { return true }
	if got := hWithV6.effectiveSpec(base); got.DNS.Strategy != "prefer_ipv4" {
		t.Fatalf("expected prefer_ipv4 preserved on dual-stack host, got %q", got.DNS.Strategy)
	}

	noTun := base
	noTun.Inbound.Tun.Enabled = false
	if got := hNoV6.effectiveSpec(noTun); got.DNS.Strategy != "prefer_ipv4" {
		t.Fatalf("expected non-TUN strategy unchanged, got %q", got.DNS.Strategy)
	}
}

func TestEffectiveSpecAutoResolvesBundledOMHYForCompileAndTUN(t *testing.T) {
	bundledPath := filepath.Join(t.TempDir(), xraypin.BundledOMHYFilename)
	h := New()
	h.hasIPv6 = func() bool { return true }
	h.resolveOMHY = func(cfg spec.XrayBridgeConfig) (spec.XrayBridgeConfig, bool) {
		return spec.ResolveOMHYBridgeWith(cfg, func() (string, bool) { return bundledPath, true })
	}

	base := spec.Default()
	base.Inbound.Tun.Enabled = true
	base.Nodes = []spec.Node{{
		ID:       "omhy1",
		Tag:      "OMHY Edge",
		Outbound: []byte(`{"type":"oh-my-hysteria","server":"omhy.example.com","server_port":443,"password":"pw","tls":{"enabled":true}}`),
	}}

	effective := h.effectiveSpec(base)
	if !effective.OMHYBridge.Enabled || effective.OMHYBridge.BinaryPath != bundledPath || effective.OMHYBridge.SHA256 != xraypin.BundledOMHYSHA256 {
		t.Fatalf("effectiveSpec did not auto-resolve bundled OMHY: %+v", effective.OMHYBridge)
	}
	plan, err := compile.Prepare(effective)
	if err != nil {
		t.Fatalf("compile.Prepare failed: %v", err)
	}
	if len(plan.OMHY) != 1 || plan.OMHY[0].ID != "omhy1" {
		t.Fatalf("plan.OMHY missing auto-resolved node: %+v", plan.OMHY)
	}
	opts, _, err := plan.Build(context.Background(), map[string]compile.BridgeEndpoint{
		"omhy1": {Port: 10808, Username: "u", Password: "p"},
	}, compile.BridgePaths{})
	if err != nil {
		t.Fatalf("plan.Build failed: %v", err)
	}
	foundBypass := false
	for _, r := range opts.Route.Rules {
		for _, pat := range r.DefaultOptions.ProcessPathRegex {
			if regexp.MustCompile(pat).MatchString(bundledPath) {
				foundBypass = true
			}
		}
	}
	if !foundBypass {
		t.Fatal("TUN process_path_regex bypass missing bundled oh-my-hysteria.exe")
	}
	foundDNSServer := false
	for _, r := range opts.DNS.Rules {
		if slices.Contains(r.DefaultOptions.Domain, "omhy.example.com") {
			foundDNSServer = true
		}
	}
	if !foundDNSServer {
		t.Fatal("DNS bridgeServers bypass missing OMHY server domain")
	}
	if digest := startupDigestFor(base, effective, plan.StartupDigest()); digest != base.StartupDigest() {
		t.Fatalf("startupDigestFor diverged from caller auto-mode digest: %q vs %q", digest, base.StartupDigest())
	}

	// Explicit disable and custom override must not be overwritten by bundled binary.
	disabled := base
	disabled.OMHYBridge = spec.XrayBridgeConfig{Disabled: true}
	if got := h.effectiveSpec(disabled); got.OMHYBridge.Enabled || !got.OMHYBridge.Disabled {
		t.Fatalf("effectiveSpec overrode explicit disable: %+v", got.OMHYBridge)
	}
	custom := base
	custom.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "custom.exe"), SHA256: strings.Repeat("d", 64)}
	if got := h.effectiveSpec(custom); got.OMHYBridge != custom.OMHYBridge {
		t.Fatalf("effectiveSpec overrode custom OMHY config: %+v", got.OMHYBridge)
	}
}
