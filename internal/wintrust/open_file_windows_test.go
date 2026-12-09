//go:build windows

package wintrust

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenFileLocksAndVerifiesCanonicalPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "ferry-core.exe")
	const body = "verified-service-core"
	if err := os.WriteFile(target, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := OpenFile(target)
	if err != nil {
		t.Fatalf("OpenFile failed: %v", err)
	}
	defer file.Close()
	if file.FinalPath() == "" {
		t.Fatal("expected canonical FinalPath")
	}
	if f, err := os.OpenFile(target, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Fatal("OpenFile allowed concurrent writer")
	}
	sum, n, err := file.Digest(1024)
	if err != nil || n != int64(len(body)) || len(sum) != 64 {
		t.Fatalf("unexpected digest result: sum=%q n=%d err=%v", sum, n, err)
	}
	if _, err := OpenFile(dir); err == nil {
		t.Fatal("OpenFile must reject directories")
	}
	if _, err := OpenFile(`relative\ferry-core.exe`); err == nil {
		t.Fatal("OpenFile must reject relative paths")
	}
}
