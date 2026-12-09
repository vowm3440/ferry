package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/store"
)

func v1MigrationFixture(t *testing.T) (*Session, *store.File, []byte) {
	t.Helper()
	s, _ := configured(t)
	state := s.snapshot()
	state.Version = 1
	state.DeveloperAssets = developerAssets{}
	data, e := json.MarshalIndent(state, "", " ")
	if e != nil {
		t.Fatal(e)
	}
	f := store.New(filepath.Join(t.TempDir(), "state.dat"))
	if e = f.Save(data); e != nil {
		t.Fatal(e)
	}
	s, e = NewPersistentSession(&remoteFixture{}, f)
	if e != nil {
		t.Fatal(e)
	}
	return s, f, data
}

func TestV1BackupPrecedesFirstV2Write(t *testing.T) {
	s, f, before := v1MigrationFixture(t)
	dir := filepath.Dir(f.Path())
	archive := filepath.Join(dir, "state.pre-v2.dat")
	if _, e := os.Stat(archive); !os.IsNotExist(e) {
		t.Fatalf("read-only load unexpectedly wrote backup: %v", e)
	}
	_, _, settings := s.Services()
	if e := settings.SetTheme(context.Background(), "light"); e != nil {
		t.Fatal(e)
	}
	prior, e := store.New(archive).Load()
	if e != nil || !bytes.Equal(prior, before) {
		t.Fatal("original v1 bytes not recoverable")
	}
	archiveBytes, _ := os.ReadFile(archive)
	next, e := f.Load()
	if e != nil {
		t.Fatal(e)
	}
	var st savedSession
	if json.Unmarshal(next, &st) != nil || st.Version != 2 {
		t.Fatal("missing v2 save")
	}
	if e = settings.SetTheme(context.Background(), "dark"); e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(archive)
	if !bytes.Equal(archiveBytes, after) {
		t.Fatal("subsequent save overwrote migration backup")
	}
}

func TestV1BackupFailureLeavesRunningSessionAndDiskUntouched(t *testing.T) {
	s, f, before := v1MigrationFixture(t)
	if e := os.Mkdir(filepath.Join(filepath.Dir(f.Path()), "state.pre-v2.dat"), 0700); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	c, _, settings := s.Services()
	if e := c.Start(ctx); e != nil {
		t.Fatal(e)
	}
	r := s.remote.(*remoteFixture)
	starts := r.starts
	revision := s.revision
	v, _ := settings.Get(ctx)
	v.MixedPort++
	if e := settings.Set(ctx, v); e == nil {
		t.Fatal("read-only migration destination ignored")
	}
	if s.revision != revision || r.starts != starts || r.state.Status != "running" {
		t.Fatal("failed upgrade disturbed current runtime")
	}
	data, _ := f.Load()
	if !bytes.Equal(data, before) {
		t.Fatal("primary changed on blocked archive")
	}
}

func TestChangedV1PrimaryIsNotOverwritten(t *testing.T) {
	s, f, _ := v1MigrationFixture(t)
	other := s.snapshot()
	other.Version = 1
	other.Settings.Theme = "dark"
	newer, _ := json.Marshal(other)
	if e := f.Save(newer); e != nil {
		t.Fatal(e)
	}
	if e := (&Settings{s}).SetTheme(context.Background(), "light"); e == nil {
		t.Fatal("stale session overwrote independently changed v1")
	}
	got, _ := f.Load()
	if !bytes.Equal(got, newer) {
		t.Fatal("concurrent v1 update was lost")
	}
}
