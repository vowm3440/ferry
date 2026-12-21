//go:build windows

package main

import (
	"strings"
	"testing"
)

func TestBaseWebviewOptions(t *testing.T) {
	opts := baseWebviewOptions("profile")
	seenFeatures := make(map[string]bool, len(opts.DisabledFeatures))
	for _, feature := range opts.DisabledFeatures {
		if seenFeatures[feature] {
			t.Errorf("duplicate disabled feature %q", feature)
		}
		seenFeatures[feature] = true
	}
	for _, feature := range []string{
		"Spellcheck", "WebPayments", "PasswordManager", "msEdgeCollections",
		"msEdgeShopping", "msEdgeWallet", "msEdgeWorkspaces", "PaintHolding",
	} {
		if !seenFeatures[feature] {
			t.Errorf("missing disabled feature %q", feature)
		}
	}

	seenArgs := make(map[string]bool, len(opts.AdditionalBrowserArgs))
	for _, arg := range opts.AdditionalBrowserArgs {
		seenArgs[arg] = true
		if strings.HasPrefix(arg, "--disable-features") {
			t.Errorf("disabled features must use WindowsOptions.DisabledFeatures, got %q", arg)
		}
	}
	for _, arg := range []string{
		"--disable-webgl", "--disable-webgl2", "--disable-3d-apis",
		"--disable-gpu-shader-disk-cache", "--disable-extensions", "--disable-speech-api",
	} {
		if !seenArgs[arg] {
			t.Errorf("missing browser argument %q", arg)
		}
	}
	if !seenArgs[`--js-flags="--optimize-for-size --max-semi-space-size=2"`] {
		t.Error("js-flags argument does not preserve the quoted, space-separated V8 flags")
	}
	for _, arg := range opts.AdditionalBrowserArgs {
		if arg == "--disable-gpu" || arg == "--disable-accelerated-2d-canvas" {
			t.Errorf("unexpected rendering fallback argument %q", arg)
		}
	}
}
