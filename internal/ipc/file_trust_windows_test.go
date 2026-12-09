//go:build windows

package ipc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ferry/internal/wintrust"
	"golang.org/x/sys/windows"
)

func TestInstallDirectoryRejectsDeleteChildAlone(t *testing.T) {
	for _, tc := range []struct {
		rights  string
		allowed bool
	}{
		{"0x00000040", false}, {"0x00000020", true},
	} {
		sd, err := windows.SecurityDescriptorFromString("O:SYD:P(A;;" + tc.rights + ";;;BU)")
		if err != nil {
			t.Fatal(err)
		}
		if got := verifySecurityDescriptor(sd) == nil; got != tc.allowed {
			t.Errorf("rights %s accepted = %v, want %v", tc.rights, got, tc.allowed)
		}
	}
}

func TestPeerRequiresInstalledHashAndConfiguredSignerOnLockedImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "peer.exe")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	const good = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	bad := strings.Repeat("0", 64)
	for _, tc := range []struct {
		digest               string
		pins, signer, accept bool
	}{
		{good, true, true, true}, {good, true, false, false},
		{bad, true, true, false}, {bad, true, false, false},
		{"", true, true, false}, {"", false, false, false},
		{good, false, false, true}, {bad, false, false, false},
	} {
		v := WinPeerVerifier{}
		if tc.pins {
			v.Pins = []string{bad}
		}
		v.verifySigner = func(file *wintrust.VerifiedFile, pins []string) (string, error) {
			if !tc.pins || len(pins) != 1 || pins[0] != bad {
				t.Fatal("unexpected signer check")
			}
			if f, err := os.OpenFile(file.FinalPath(), os.O_WRONLY, 0); err == nil {
				f.Close()
				t.Fatal("signer received an unlocked image")
			}
			if !tc.signer {
				return "", errors.New("fixture signer rejected")
			}
			return bad, nil
		}
		id, release, err := v.verifyImage(1, "user", path, tc.digest)
		if release != nil {
			defer release()
		}
		if (err == nil) != tc.accept {
			t.Fatalf("%+v accepted = %v (%v)", tc, err == nil, err)
		}
		if tc.accept && (id.ImagePath == "" || id.SignerPin == "" || release == nil) {
			t.Fatal("missing peer identity or lock")
		}
		if release != nil {
			release()
		}
	}
}

func TestVerifyServerOpenFileChecksHashAndHoldsLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ferry-core.exe")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	const good = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	v := WinPeerVerifier{}
	id, release, err := v.verifyImageWith(1, sidSystem, path, good, wintrust.OpenFile)
	if err != nil {
		t.Fatalf("verifyImageWith(OpenFile) failed: %v", err)
	}
	defer release()
	if id.ImagePath == "" || id.SignerPin != "sha256:"+good {
		t.Fatalf("unexpected identity: %+v", id)
	}
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Fatal("verifyImageWith(OpenFile) did not hold write-exclusive file lock")
	}
}

func TestHashFileLockedReadsCurrentBytesWithIdenticalMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.bin")
	stamp := time.Unix(1700000000, 0)
	var first string
	for _, contents := range []string{"first", "other"} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		digest, _, release, err := HashFileLocked(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := release(); err != nil {
			t.Fatal(err)
		}
		if digest == first {
			t.Fatal("distinct current bytes received the same cached hash")
		}
		first = digest
	}
}
