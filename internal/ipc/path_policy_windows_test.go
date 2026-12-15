//go:build windows

package ipc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHashFileLockedFollowsParentJunctionAndRejectsFinalReparse(t *testing.T) {
	source := t.TempDir()
	target := t.TempDir()
	exe := filepath.Join(target, "Ferry.bin")
	if err := os.WriteFile(exe, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(source, "current")
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Skipf("directory junction unavailable: %v (%s)", err, output)
	}
	digest, finalPath, release, err := HashFileLocked(filepath.Join(junction, "Ferry.bin"))
	if err != nil {
		t.Fatalf("parent junction rejected: %v", err)
	}
	if digest == "" || !strings.Contains(strings.ToLower(finalPath), strings.ToLower(filepath.Base(target))) {
		t.Fatalf("resolved GUI image = %q, digest present %v", finalPath, digest != "")
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	finalLink := filepath.Join(source, "Ferry-link.bin")
	if err := os.Symlink(exe, finalLink); err != nil {
		t.Skipf("file symlink unavailable: %v", err)
	}
	if _, _, closeFile, err := HashFileLocked(finalLink); err == nil {
		_ = closeFile()
		t.Fatal("final executable reparse point was accepted")
	}
}

func TestResolveGUIImagePathFollowsParentButKeepsFinalName(t *testing.T) {
	root := t.TempDir()
	target := t.TempDir()
	link := filepath.Join(root, "current")
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("directory junction unavailable: %v (%s)", err, output)
	}
	path, err := resolveGUIImagePath(filepath.Join(link, "Ferry-link.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != target || filepath.Base(path) != "Ferry-link.exe" {
		t.Fatalf("resolved path = %q", path)
	}
}
