package rulesets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestListChecksBytesWhenMetadataDoesNotChange(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "geosite-cn.srs")
	valid := fixtureSRS(t, "test.example")
	writeFixture(t, path, valid)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	m := New(root)
	status := func() string {
		for _, entry := range m.List() {
			if entry.ID == "geosite-cn" {
				return entry.Status
			}
		}
		return ""
	}
	if got := status(); got != "ready" {
		t.Fatal(got)
	}
	writeFixture(t, path, make([]byte, len(valid)))
	if err = os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != "invalid" {
		t.Fatalf("changed bytes reported %s", got)
	}
	if _, err = m.Load("geosite-cn"); err == nil {
		t.Fatal("invalid resource loaded")
	}
	writeFixture(t, path, valid)
	if err = os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != "ready" {
		t.Fatalf("restored bytes reported %s", got)
	}
}
