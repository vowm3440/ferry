//go:build windows

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/store"
	"golang.org/x/sys/windows"
)

type snapshotRemote struct {
	remoteFixture
	stops int
}

func (r *snapshotRemote) Stop(ctx context.Context) error {
	r.stops++
	return r.remoteFixture.Stop(ctx)
}

func restoreFixtures(t *testing.T) map[string]func(*System) error {
	t.Helper()
	source, _ := configured(t)
	ctx := context.Background()
	dir := t.TempDir()
	legacy, portable := filepath.Join(dir, "account.bak"), filepath.Join(dir, "portable.bak")
	if err := source.System().ExportBackup(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	if err := source.System().ExportPortableBackup(ctx, portable, "portable-pass"); err != nil {
		t.Fatal(err)
	}
	return map[string]func(*System) error{
		"legacy":          func(s *System) error { return s.RestoreBackup(ctx, legacy) },
		"detected legacy": func(s *System) error { return s.RestorePortableBackup(ctx, legacy, "") },
		"portable":        func(s *System) error { return s.RestorePortableBackup(ctx, portable, "portable-pass") },
	}
}

func savedTarget(t *testing.T) (*Session, *snapshotRemote, string) {
	t.Helper()
	dir := t.TempDir()
	r := &snapshotRemote{}
	s, err := NewPersistentSession(r, store.New(filepath.Join(dir, "state.dat")))
	if err != nil {
		t.Fatal(err)
	}
	cfg := s.snapshot()
	cfg.Config.Mode = "global"
	if err := s.commit(cfg); err != nil {
		t.Fatal(err)
	}
	r.state.Status = "running"
	return s, r, dir
}

func readSnapshotFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func lockSnapshotTarget(t *testing.T, path string) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(handle) })
}

func TestSnapshotFailureAbortsEveryRestoreBeforeCoreChanges(t *testing.T) {
	for format, restore := range restoreFixtures(t) {
		for _, fault := range []string{"locked snapshot", "unreadable original", "invalid directory"} {
			t.Run(format+"/"+fault, func(t *testing.T) {
				s, remote, dir := savedTarget(t)
				current := filepath.Join(dir, "state.dat")
				snapshot := filepath.Join(dir, "state.pre-restore.dat")
				if err := store.New(snapshot).Save([]byte(`{"previous":true}`)); err != nil {
					t.Fatal(err)
				}
				switch fault {
				case "locked snapshot":
					lockSnapshotTarget(t, snapshot)
				case "unreadable original":
					if err := os.WriteFile(current, []byte("damaged original"), 0600); err != nil {
						t.Fatal(err)
					}
				case "invalid directory":
					s.SetDataDirs(current, dir, nil)
				}
				before := readSnapshotFile(t, current)
				previous := readSnapshotFile(t, snapshot)
				revision := s.revision
				err := restore(s.System())
				if err == nil || s.revision != revision || remote.stops != 0 || remote.starts != 0 || s.config.Mode != "global" {
					t.Fatalf("snapshot failure reached apply: revision=%d stops=%d starts=%d mode=%s err=%v", s.revision, remote.stops, remote.starts, s.config.Mode, err)
				}
				if !bytes.Equal(before, readSnapshotFile(t, current)) || !bytes.Equal(previous, readSnapshotFile(t, snapshot)) {
					t.Fatal("failed snapshot changed original or previous snapshot file")
				}
			})
		}
	}
}

func TestRestoreSnapshotUsesOriginalStorageBytesAndSibling(t *testing.T) {
	restore := restoreFixtures(t)["portable"]
	s, _, dir := savedTarget(t)
	s.SetDataDirs("", "", nil)
	snapshot := filepath.Join(dir, "state.pre-restore.dat")
	original, _ := json.MarshalIndent(s.snapshot(), "", "  ")
	if err := s.storage.Save(original); err != nil {
		t.Fatal(err)
	}
	if err := restore(s.System()); err != nil {
		t.Fatal(err)
	}
	before, err := store.New(snapshot).Load()
	if err != nil || !bytes.Equal(before, original) {
		t.Fatalf("canonical snapshot lost original persisted bytes: %v", err)
	}
	freshDir := t.TempDir()
	fresh, err := NewPersistentSession(&remoteFixture{}, store.New(filepath.Join(freshDir, "state.dat")))
	if err != nil {
		t.Fatal(err)
	}
	if err := restore(fresh.System()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(freshDir, "state.pre-restore.dat")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a fresh path has no previous state: %v", err)
	}
}

func TestRestoreRejectsMissingPreviouslyLoadedState(t *testing.T) {
	restore := restoreFixtures(t)["legacy"]
	saved, remote, dir := savedTarget(t)
	path := filepath.Join(dir, "state.dat")
	loaded, err := NewPersistentSession(remote, saved.storage)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, session := range []*Session{loaded, saved} {
		revision := session.revision
		if err := restore(session.System()); err == nil || remote.stops != 0 || session.revision != revision {
			t.Fatalf("previously persisted state treated as fresh: %v", err)
		}
	}
}
