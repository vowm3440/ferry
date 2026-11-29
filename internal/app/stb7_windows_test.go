//go:build windows

package app

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestSTB7DeepLinkDetectsMachineFallbackAndUserOverride(t *testing.T) {
	base := `Software\FerryTest\` + strings.ReplaceAll(t.Name(), "/", "_")
	userPath := base + `\UserClasses\ferry`
	machinePath := base + `\MachineClasses\ferry`
	t.Cleanup(func() {
		_ = deleteDeepLinkTreeAt(registry.CURRENT_USER, userPath)
		_ = deleteDeepLinkTreeAt(registry.CURRENT_USER, machinePath)
		_ = registry.DeleteKey(registry.CURRENT_USER, base+`\UserClasses`)
		_ = registry.DeleteKey(registry.CURRENT_USER, base+`\MachineClasses`)
		_ = registry.DeleteKey(registry.CURRENT_USER, base)
	})

	exe := filepath.Join(t.TempDir(), "Ferry.exe")
	otherExe := filepath.Join(t.TempDir(), "Other.exe")
	reg := &RegistryDeepLink{
		KeyPath:        userPath,
		MachineKeyPath: machinePath,
		machineRoot:    registry.CURRENT_USER,
		Executable:     exe,
	}

	// Initially neither user nor machine key exists.
	if ok, err := reg.Registered(); err != nil || ok {
		t.Fatalf("expected unregistered initially: ok=%v err=%v", ok, err)
	}

	// Installer writes machine key -> Registered() must detect it!
	if err := writeDeepLinkTreeAt(registry.CURRENT_USER, machinePath, exe); err != nil {
		t.Fatalf("write machine key failed: %v", err)
	}
	if ok, err := reg.Registered(); err != nil || !ok {
		t.Fatalf("expected HKLM fallback registration to be detected: ok=%v err=%v", ok, err)
	}

	// HKCU pointing elsewhere overrides HKLM in Windows HKCR merged view.
	if err := writeDeepLinkTreeAt(registry.CURRENT_USER, userPath, otherExe); err != nil {
		t.Fatalf("write user override key failed: %v", err)
	}
	if ok, err := reg.Registered(); err != nil || ok {
		t.Fatalf("expected HKCU override pointing to other exe to report false: ok=%v err=%v", ok, err)
	}

	// SetRegistered(true) updates HKCU to current exe.
	if err := reg.SetRegistered(true); err != nil {
		t.Fatalf("SetRegistered(true) failed: %v", err)
	}
	if ok, err := reg.Registered(); err != nil || !ok {
		t.Fatalf("expected Registered()=true after SetRegistered(true): ok=%v err=%v", ok, err)
	}

	// SetRegistered(false) removes both HKCU and machine key when permitted.
	if err := reg.SetRegistered(false); err != nil {
		t.Fatalf("SetRegistered(false) failed: %v", err)
	}
	if ok, err := reg.Registered(); err != nil || ok {
		t.Fatalf("expected Registered()=false after unregister: ok=%v err=%v", ok, err)
	}
}

func TestSTB7SilentInstallerParamsIncludeLaunch(t *testing.T) {
	params := silentInstallerParams()
	if !strings.Contains(params, "/S") || !strings.Contains(params, "/LAUNCH") {
		t.Fatalf("expected silent installer params to include /S and /LAUNCH, got %q", params)
	}
}
