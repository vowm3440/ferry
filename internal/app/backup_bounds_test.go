package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/store"
)

func largeBackupSession(t *testing.T, dir string) *Session {
	t.Helper()
	s, err := NewPersistentSession(&remoteFixture{}, store.New(filepath.Join(dir, "state.dat")))
	if err != nil {
		t.Fatal(err)
	}
	outbound := json.RawMessage(`{"type":"socks","server":"198.51.100.1","server_port":1080,"password":"` + strings.Repeat("x", 8110) + `"}`)
	sub := subscription{view: Subscription{ID: "bulk", Name: "Bulk", NodeCount: 500}}
	for i := range 500 {
		id := fmt.Sprintf("node-%03d", i)
		s.config.Nodes = append(s.config.Nodes, spec.Node{ID: id, Tag: id, Outbound: outbound})
		sub.nodeIDs = append(sub.nodeIDs, id)
	}
	sub.rawNodes = cloneSpecNodes(s.config.Nodes)
	s.subs = []subscription{sub}
	cfg, _ := json.Marshal(s.config)
	if len(cfg) > (4<<20) || len(cfg) < (4<<20)-(128<<10) {
		t.Fatalf("fixture configuration size: %d", len(cfg))
	}
	state := s.snapshot()
	raw, err := json.Marshal(state)
	if err != nil || len(raw) < (8<<20)-(256<<10) || len(raw) > (8<<20) {
		t.Fatalf("fixture session size: %d, %v", len(raw), err)
	}
	if err := s.commit(state); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPortableNearMaxFullSessionThroughSystem(t *testing.T) {
	ctx := context.Background()
	source := largeBackupSession(t, t.TempDir())
	file := filepath.Join(t.TempDir(), "bulk.ferry")
	if err := source.System().ExportPortableBackup(ctx, file, "portable-test"); err != nil {
		t.Fatal(err)
	}
	info, err := source.System().InspectBackup(ctx, file)
	if err != nil || info.Format != "portable" {
		t.Fatalf("failed to inspect own near-limit export: %+v, %v", info, err)
	}
	sink := store.New(filepath.Join(t.TempDir(), "state.dat"))
	target, err := NewPersistentSession(&remoteFixture{}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if err := target.System().RestorePortableBackup(ctx, file, "portable-test"); err != nil {
		t.Fatal(err)
	}
	raw, err := sink.Load()
	if err != nil {
		t.Fatal(err)
	}
	state, err := decodeSession(raw)
	if err != nil || len(state.Subs) != 1 || len(state.Subs[0].RawNodes) != 500 {
		t.Fatalf("restored session failed validation: %v", err)
	}
	for _, nodes := range [][]spec.Node{state.Config.Nodes, state.Subs[0].RawNodes} {
		got, _ := json.Marshal(nodes)
		want, _ := json.Marshal(source.config.Nodes)
		if sha256.Sum256(got) != sha256.Sum256(want) {
			t.Fatal("restored nodes differ from original")
		}
	}
}

func TestInspectBackupHonorsFileFormatLimits(t *testing.T) {
	const portableLimit = 4*(((8<<20)+16+2)/3) + (64 << 10)
	sealed, err := store.SealPortable([]byte(`{}`), "portable-test")
	if err != nil {
		t.Fatal(err)
	}
	s := NewSession(&remoteFixture{}).System()
	path := filepath.Join(t.TempDir(), "boundary.ferry")
	for _, tc := range []struct {
		name string
		data []byte
		ok   bool
	}{
		{"portable exact", append(bytes.Clone(sealed), bytes.Repeat([]byte{' '}, portableLimit-len(sealed))...), true},
		{"portable over", append(bytes.Clone(sealed), bytes.Repeat([]byte{' '}, portableLimit+1-len(sealed))...), false},
		{"DPAPI over", append([]byte("FERRY-STATE\x01"), make([]byte, (8<<20)+(64<<10)+1-len("FERRY-STATE\x01"))...), false},
		{"DPAPI missing payload", []byte("FERRY-STATE\x01"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			_, err := s.InspectBackup(context.Background(), path)
			if (err == nil) != tc.ok {
				t.Fatalf("file size %d: %v", len(tc.data), err)
			}
		})
	}
}
