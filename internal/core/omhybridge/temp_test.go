package omhybridge

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func privateTestRoot(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for _, name := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(name, base)
	}
	if filepath.Clean(os.TempDir()) != filepath.Clean(base) {
		t.Fatal("temporary directory isolation unavailable")
	}
	return tempRoot()
}

func TestImmediateRestartSweepsAbandonedSecrets(t *testing.T) {
	privateTestRoot(t)
	d, err := newRunDir(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.write(1, []byte("old")); err != nil {
		t.Fatal(err)
	}
	d.lock.Close()
	d.root.Close()
	restart, err := newRunDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer restart.close()
	if _, err = os.Stat(d.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("fresh crash-left configuration survived restart")
	}
}

func TestPrivateRunFilesAndSweep(t *testing.T) {
	root := privateTestRoot(t)
	live, err := newRunDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer live.close()
	path, err := live.write(0, []byte("test"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "omhy-0.yaml" {
		t.Fatal("unexpected file name")
	}
	if _, err = live.write(0, []byte("overwrite")); err == nil {
		t.Fatal("overwrote a preexisting file")
	}
	if runtime.GOOS != "windows" {
		for p, mode := range map[string]os.FileMode{root: 0700, live.path: 0700, path: 0600} {
			if info, err := os.Stat(p); err != nil || info.Mode().Perm() != mode {
				t.Fatal("insecure permissions")
			}
		}
	}
	stale, err := newRunDir(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stale.write(4, []byte("old")); err != nil {
		t.Fatal(err)
	}
	stale.lock.Close()
	stale.root.Close()
	other := filepath.Join(root, "unrelated")
	if err = os.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	for _, p := range []string{live.path, stale.path, other} {
		if err = os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err = SweepStaleTempDirs(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(stale.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale run survived")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "test" {
		t.Fatal("active run touched")
	}
	if _, err = os.Stat(other); err != nil {
		t.Fatal("unrelated directory touched")
	}
}
