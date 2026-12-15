package xraypin

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestResolveBundledOMHYVerifiesCachesAndInvalidates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, BundledOMHYFilename)
	payload := []byte("synthetic-omhy-binary-v1.4.1")
	wantHash := sha256Hex(payload)

	// Missing binary returns false.
	if got, ok := resolveBundledOMHY(wantHash, false, dir); ok || got != "" {
		t.Fatalf("missing binary resolved to %q (%v)", got, ok)
	}

	// Valid binary verifies and caches cleanly.
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok := resolveBundledOMHY(wantHash, false, dir)
	if !ok || !strings.EqualFold(filepath.Base(got), BundledOMHYFilename) {
		t.Fatalf("expected verified path, got %q (%v)", got, ok)
	}
	if got2, ok2 := resolveBundledOMHY(wantHash, false, dir); !ok2 || got2 != got {
		t.Fatalf("cached lookup mismatch: %q (%v) vs %q", got2, ok2, got)
	}

	// Read-only file mode verifies the same binary.
	if gotRO, okRO := resolveBundledOMHY(wantHash, true, dir); !okRO || !strings.EqualFold(gotRO, got) {
		t.Fatalf("fileOnly lookup mismatch: %q (%v)", gotRO, okRO)
	}

	// Wrong hash is rejected.
	if bad, ok := resolveBundledOMHY(strings.Repeat("0", 64), false, dir); ok || bad != "" {
		t.Fatalf("wrong hash accepted: %q (%v)", bad, ok)
	}

	// Modifying file invalidates cache and rejects mismatch.
	tampered := []byte("tampered-omhy-binary-content-changed")
	if err := os.WriteFile(path, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, future, future)
	if bad, ok := resolveBundledOMHY(wantHash, false, dir); ok || bad != "" {
		t.Fatalf("tampered file passed stale cache: %q (%v)", bad, ok)
	}

	// Deleting file invalidates cache.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if bad, ok := resolveBundledOMHY(wantHash, false, dir); ok || bad != "" {
		t.Fatalf("deleted file passed stale cache: %q (%v)", bad, ok)
	}
}

func TestResolveBundledOMHYSearchesMultipleDirsInOrder(t *testing.T) {
	emptyDir := t.TempDir()
	badDir := t.TempDir()
	goodDir := t.TempDir()
	payload := []byte("second-dir-valid-omhy")
	wantHash := sha256Hex(payload)

	if err := os.WriteFile(filepath.Join(badDir, BundledOMHYFilename), []byte("wrong"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goodDir, BundledOMHYFilename), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	got, ok := resolveBundledOMHY(wantHash, false, "", emptyDir, badDir, goodDir)
	if !ok || !strings.EqualFold(filepath.Dir(got), goodDir) {
		t.Fatalf("expected fallback to goodDir %q, got %q (%v)", goodDir, got, ok)
	}
}

func TestResolveBundledOMHYRejectsDirectoryAndUNC(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, BundledOMHYFilename), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, ok := ResolveBundledOMHY(dir); ok || got != "" {
		t.Fatalf("directory named %s accepted: %q", BundledOMHYFilename, got)
	}
	if got, ok := ResolveBundledOMHY(`\\server\share`); ok || got != "" {
		t.Fatalf("UNC dir accepted: %q", got)
	}
}

func TestResolveBundledOMHYRealPreStagedBinary(t *testing.T) {
	binDir, err := filepath.Abs(filepath.Join("..", "..", "bin"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(binDir, BundledOMHYFilename)); os.IsNotExist(err) {
		t.Skip("pre-staged bin/oh-my-hysteria.exe not present in this checkout")
	}
	got, ok := ResolveBundledOMHY(binDir)
	if !ok || !strings.EqualFold(filepath.Base(got), BundledOMHYFilename) {
		t.Fatalf("expected real bin/%s to verify against BundledOMHYSHA256, got %q (%v)", BundledOMHYFilename, got, ok)
	}
	if gotRO, okRO := ResolveBundledOMHYFile(binDir); !okRO || !strings.EqualFold(gotRO, got) {
		t.Fatalf("expected ResolveBundledOMHYFile to verify real binary, got %q (%v)", gotRO, okRO)
	}
}
