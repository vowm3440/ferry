package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/store"
)

func TestCorpusPortableBackupRoundTrip(t *testing.T) {
	ctx := context.Background()
	raw, err := os.ReadFile(filepath.Join("..", "convert", "testdata", "corpus", "singbox_full_bundle.json"))
	if err != nil {
		t.Fatalf("read corpus fixture: %v", err)
	}

	srcDir := t.TempDir()
	src, err := NewPersistentSession(&remoteFixture{}, store.New(filepath.Join(srcDir, "state.dat")))
	if err != nil {
		t.Fatal(err)
	}
	src.SetDataDirs(srcDir, filepath.Join(srcDir, "logs"), nil)

	if _, err := src.Subs().AddFromText(ctx, "corpus-bundle", string(raw)); err != nil {
		t.Fatalf("AddFromText(corpus): %v", err)
	}
	if _, err := src.Rules().Save(ctx, spec.Rule{
		Name:    "Corpus app rule",
		Enabled: true,
		Apps:    []string{"browser.exe"},
		Hosts:   []string{"example.com"},
		Ports:   []string{"443"},
		Network: "tcp",
		Action:  "proxy",
	}); err != nil {
		t.Fatalf("Rules.Save: %v", err)
	}

	_, _, srcSettings := src.Services()
	cfg, err := srcSettings.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tun.Excludes = []string{"192.0.2.0/24", "198.51.100.0/24"}
	cfg.Tun.FakeIP = true
	cfg.DNS.Strategy = "prefer_ipv4"
	cfg.DNS.Servers = []spec.DNSServer{{ID: "corp-dns", Name: "Corp DNS", Address: "udp://192.0.2.53:53", Detour: "direct"}}
	cfg.DNS.Rules = []spec.DNSRule{{ID: "corp-dns-rule", Name: "Corp DNS Rule", Enabled: true, Domains: []string{"corp.example.com"}, Server: "corp-dns"}}
	cfg.DNS.Hosts = []spec.HostEntry{{Domain: "intranet.example.com", IPs: []string{"192.0.2.10"}}}
	cfg.DNS.FakeIPFilter = []string{"*.example.test"}
	if err := srcSettings.Set(ctx, cfg); err != nil {
		t.Fatalf("Settings.Set: %v", err)
	}

	src.mu.Lock()
	wantConfig := src.config.Clone()
	src.mu.Unlock()
	if len(wantConfig.Nodes) != 12 || len(wantConfig.Groups) < 2 {
		t.Fatalf("unexpected imported corpus counts: nodes=%d groups=%d", len(wantConfig.Nodes), len(wantConfig.Groups))
	}

	backupPath := filepath.Join(t.TempDir(), "corpus-state.ferrybak")
	const passphrase = "Fixture-Portable-Pass#2026"
	if err := src.System().ExportPortableBackup(ctx, backupPath, passphrase); err != nil {
		t.Fatalf("ExportPortableBackup: %v", err)
	}

	dstDir := t.TempDir()
	dst, err := NewPersistentSession(&remoteFixture{}, store.New(filepath.Join(dstDir, "state.dat")))
	if err != nil {
		t.Fatal(err)
	}
	dst.SetDataDirs(dstDir, filepath.Join(dstDir, "logs"), nil)
	if err := dst.System().RestorePortableBackup(ctx, backupPath, passphrase); err != nil {
		t.Fatalf("RestorePortableBackup: %v", err)
	}

	dst.mu.Lock()
	gotConfig := dst.config.Clone()
	dst.mu.Unlock()

	if len(gotConfig.Nodes) != len(wantConfig.Nodes) {
		t.Fatalf("restored nodes = %d, want %d", len(gotConfig.Nodes), len(wantConfig.Nodes))
	}
	for i := range wantConfig.Nodes {
		w, g := wantConfig.Nodes[i], gotConfig.Nodes[i]
		if w.ID != g.ID || w.Tag != g.Tag || w.Detour != g.Detour {
			t.Fatalf("node[%d] metadata mismatch: got=%+v want=%+v", i, g, w)
		}
		var wo, goObj map[string]any
		_ = json.Unmarshal(w.Outbound, &wo)
		_ = json.Unmarshal(g.Outbound, &goObj)
		if !reflect.DeepEqual(wo, goObj) {
			t.Fatalf("node %q outbound mismatch after portable restore:\n got=%#v\nwant=%#v", w.Tag, goObj, wo)
		}
	}
	if !reflect.DeepEqual(gotConfig.Groups, wantConfig.Groups) {
		t.Fatalf("groups mismatch:\n got=%+v\nwant=%+v", gotConfig.Groups, wantConfig.Groups)
	}
	if !reflect.DeepEqual(gotConfig.Rules, wantConfig.Rules) {
		t.Fatalf("rules mismatch:\n got=%+v\nwant=%+v", gotConfig.Rules, wantConfig.Rules)
	}
	wantInboundJSON, _ := json.Marshal(wantConfig.Inbound)
	gotInboundJSON, _ := json.Marshal(gotConfig.Inbound)
	wantDNSJSON, _ := json.Marshal(wantConfig.DNS)
	gotDNSJSON, _ := json.Marshal(gotConfig.DNS)
	if string(gotInboundJSON) != string(wantInboundJSON) || string(gotDNSJSON) != string(wantDNSJSON) {
		t.Fatalf("inbound/dns mismatch after portable restore:\n got Inbound=%s DNS=%s\nwant Inbound=%s DNS=%s",
			gotInboundJSON, gotDNSJSON, wantInboundJSON, wantDNSJSON)
	}
}
