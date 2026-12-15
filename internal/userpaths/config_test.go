package userpaths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveConfigDirUsesExplicitRelativePathAsAbsolute(t *testing.T) {
	got, err := ResolveConfigDir("relative-data", filepath.Join(t.TempDir(), "Ferry.exe"), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("relative override resolved to non-absolute path %q", got)
	}
}

func TestResolveConfigDirDetectsPortableDataAndMarker(t *testing.T) {
	for _, portableBy := range []string{"data", ".portable"} {
		t.Run(portableBy, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "Ferry.exe")
			if portableBy == "data" {
				if err := os.Mkdir(filepath.Join(dir, "data"), 0700); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(filepath.Join(dir, ".portable"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			got, err := ResolveConfigDir("", exe, filepath.Join(dir, "profile"), "")
			if err != nil {
				t.Fatal(err)
			}
			want := filepath.Join(dir, "data")
			if got != want {
				t.Fatalf("portable path = %q, want %q", got, want)
			}
		})
	}
}

func TestResolveConfigDirUsesLocalAppDataFallback(t *testing.T) {
	dir := t.TempDir()
	got, err := ResolveConfigDir("", filepath.Join(dir, "Ferry.exe"), "", filepath.Join(dir, "KnownLocal"))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "KnownLocal", "Ferry")
	if got != want {
		t.Fatalf("fallback path = %q, want %q", got, want)
	}
}

func TestSelectLocalAppDataUsesKnownFolderThenCacheThenHome(t *testing.T) {
	if got := SelectLocalAppData("", "known", "cache", "home"); got != "known" {
		t.Fatalf("known folder choice = %q", got)
	}
	if got := SelectLocalAppData("", "", "cache", "home"); got != "cache" {
		t.Fatalf("cache fallback = %q", got)
	}
	if got := SelectLocalAppData("", "", "", "home"); got != filepath.Join("home", "AppData", "Local") {
		t.Fatalf("home fallback = %q", got)
	}
}
