//go:build windows

package ipc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSEC1VerifySecurityDescriptorRejectsCallbackAndCreatorOwnerACE(t *testing.T) {
	// Conditional/callback allow ACE must not be silently skipped.
	sdCallback, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;GA;;;SY)(A;;GA;;;BA)(XA;;GR;;;WD;(Exists WIN://SYSAPPID))")
	if err != nil {
		t.Fatalf("failed to build callback SDDL: %v", err)
	}
	if err := verifySecurityDescriptor(sdCallback); err == nil {
		t.Fatal("expected ACCESS_ALLOWED_CALLBACK_ACE_TYPE to be rejected")
	}

	// Non-inherit-only CREATOR OWNER write ACE must be rejected.
	sdCreator, err := windows.SecurityDescriptorFromString("O:BAD:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;CO)")
	if err != nil {
		t.Fatalf("failed to build creator-owner SDDL: %v", err)
	}
	if err := verifySecurityDescriptor(sdCreator); err == nil {
		t.Fatal("expected effective CREATOR OWNER full-control ACE to be rejected")
	}

	// Clean admin/SYSTEM protected SD with explicit deny ACE must pass.
	sdClean, err := windows.SecurityDescriptorFromString("O:BAD:P(D;;GW;;;WD)(A;OICI;GA;;;SY)(A;OICI;GA;;;BA)")
	if err != nil {
		t.Fatalf("failed to build clean SDDL: %v", err)
	}
	if err := verifySecurityDescriptor(sdClean); err != nil {
		t.Fatalf("expected clean SD with deny ACE to pass, got: %v", err)
	}
}

func TestSEC1VerifyInstallTreeWalksAncestorsUpToProgramData(t *testing.T) {
	goodSD, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;GA;;;SY)(A;OICI;GA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate pre-created C:\ProgramData\Ferry owned by non-privileged user.
	userSID := currentUserSID(t)
	badParentSD, err := windows.SecurityDescriptorFromString("O:" + userSID + "D:P(A;OICI;GA;;;" + userSID + ")(A;OICI;GA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	// ProgramData itself has SYSTEM owner and Users create-folder ACE (standard Windows).
	programDataSD, err := windows.SecurityDescriptorFromString("O:SYD:(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x1201bf;;;BU)")
	if err != nil {
		t.Fatal(err)
	}

	programData := `C:\ProgramData`
	parent := `C:\ProgramData\Ferry`
	serviceDir := `C:\ProgramData\Ferry\service`

	// Case 1: Unsafe parent C:\ProgramData\Ferry must fail even if child serviceDir is locked down.
	err = verifyInstallTreeChain(serviceDir, programData, func(path string) (*windows.SECURITY_DESCRIPTOR, error) {
		switch strings.ToLower(path) {
		case strings.ToLower(serviceDir):
			return goodSD, nil
		case strings.ToLower(parent):
			return badParentSD, nil
		case strings.ToLower(programData):
			return programDataSD, nil
		default:
			return goodSD, nil
		}
	})
	if err == nil {
		t.Fatal("expected unsafe parent ProgramData\\Ferry to be rejected by ancestor verification")
	}

	// Case 2: Both serviceDir and ProgramData\Ferry safe, ProgramData owned by SYSTEM -> must pass.
	err = verifyInstallTreeChain(serviceDir, programData, func(path string) (*windows.SECURITY_DESCRIPTOR, error) {
		if strings.EqualFold(path, programData) {
			return programDataSD, nil
		}
		return goodSD, nil
	})
	if err != nil {
		t.Fatalf("expected valid ProgramData\\Ferry\\service chain to pass, got: %v", err)
	}
}

func TestSEC1WriteFileAtomicReplacesCleanly(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "auth.json")
	if err := writeFileAtomic(target, []byte(`{"v":1}`), 0o600); err != nil {
		t.Fatalf("first writeFileAtomic failed: %v", err)
	}
	if err := writeFileAtomic(target, []byte(`{"v":2}`), 0o600); err != nil {
		t.Fatalf("overwrite writeFileAtomic failed: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != `{"v":2}` {
		t.Fatalf("unexpected atomic content: %q err=%v", string(got), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "auth.json" {
		t.Fatalf("expected only final file in dir, got %v err=%v", entries, err)
	}
}
