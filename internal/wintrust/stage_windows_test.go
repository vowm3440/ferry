//go:build windows

package wintrust

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateStageOwnsLeafAndPinsDirectoryChain(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "parent")
	leaf := filepath.Join(parent, "updates")
	lock, err := PrivateStageDirectory(leaf, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	sd, err := windows.GetNamedSecurityInfo(leaf, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("stage inherits an unrestricted DACL")
	}
	if err := os.Rename(parent, parent+"-moved"); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("ancestor rename while pinned: %v", err)
	}
	lock.Close()
	if err := os.Rename(parent, parent+"-moved"); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateStageRefusesBroadExistingDirectory(t *testing.T) {
	stage := filepath.Join(t.TempDir(), "updates")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, _ := sd.DACL()
	err = windows.SetNamedSecurityInfo(stage, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	if err != nil {
		t.Fatal(err)
	}
	if lock, err := PrivateStageDirectory(stage, true); err == nil {
		lock.Close()
		t.Fatal("accepted broadly writable staging directory")
	}
}

func TestPrivateStageProtectsLegacyPrivateInheritedDACL(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "private")
	lock, err := PrivateStageDirectory(parent, true)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	leaf := filepath.Join(parent, "updates")
	if err := os.Mkdir(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	if foreign, err := PrivateStageDirectory(leaf, false); err == nil {
		foreign.Close()
		t.Fatal("read-only guard accepted inheritable stage permissions")
	}
	stage, err := PrivateStageDirectory(leaf, true)
	if err != nil {
		t.Fatal(err)
	}
	stage.Close()
	sd, err := windows.GetNamedSecurityInfo(leaf, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("private legacy directory DACL was not protected: %v", err)
	}
}

func TestLockedFileRefusesReparseAncestorAndHashesCompleteBytes(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "fixture-target"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "fixture-target", "bytes.bin")
	if err := os.WriteFile(path, []byte("harmless fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	mk := exec.Command(filepath.Join(system, "cmd.exe"), "/d", "/c", "mklink", "/J", "fixture-link", "fixture-target")
	mk.Dir = dir
	if out, err := mk.CombinedOutput(); err != nil {
		t.Fatalf("creating disposable directory junction: %v %s", err, out)
	}
	link := filepath.Join(dir, "fixture-link")
	if file, err := Open(filepath.Join(link, filepath.Base(path))); err == nil {
		file.Close()
		t.Fatal("accepted directory reparse point")
	}
	if lock, err := PrivateStageDirectory(filepath.Join(link, "updates"), true); err == nil {
		lock.Close()
		t.Fatal("created a staging directory through a junction")
	}
	if _, err := os.Lstat(filepath.Join(dir, "fixture-target", "updates")); !os.IsNotExist(err) {
		t.Fatal("junction rejection modified its target")
	}
	file, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, _, err := file.Digest(8); err == nil {
		t.Fatal("accepted a truncated digest")
	}
	if _, _, err := file.Digest(100); err != nil {
		t.Fatal(err)
	}
}
