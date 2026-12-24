package rulesets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/spec"
)

type testBundledManifest struct {
	RuleSets []struct {
		ID            string `json:"id"`
		URL           string `json:"url"`
		SHA256        string `json:"sha256"`
		SizeBytes     int64  `json:"sizeBytes"`
		SourceLicense string `json:"sourceLicense"`
		SourceProject string `json:"sourceProject"`
	} `json:"ruleSets"`
}

func TestBundledManifestMatchesAndValidatesAllRuleSets(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("bundled", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest testBundledManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	want := []string{"ads", "ads-annoyances", "ads-cn", "ads-malware", "ads-privacy", "anthropic", "apple-cn", "gemini", "geoip-cn", "geoip-private", "geosite-cn", "geosite-non-cn", "github", "google", "openai", "perplexity", "steam-cn", "xai"}
	if len(manifest.RuleSets) != len(want) {
		t.Fatalf("manifest has %d rule sets, want %d", len(manifest.RuleSets), len(want))
	}
	for index, item := range manifest.RuleSets {
		if item.ID != want[index] || item.URL == "" || item.SourceLicense == "" || item.SourceProject == "" {
			t.Fatalf("manifest entry %d = %+v", index, item)
		}
		file, err := os.ReadFile(filepath.Join("bundled", item.ID+".srs"))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(file)
		if hex.EncodeToString(digest[:]) != item.SHA256 || int64(len(file)) != item.SizeBytes {
			t.Fatalf("manifest digest or size mismatch for %s", item.ID)
		}
		if _, err := validateSRS(file); err != nil {
			t.Fatalf("%s is not a valid SRS: %v", item.ID, err)
		}
	}
}

func TestBundledFallbackHonorsCachePackagedAndURLPriority(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	packaged := filepath.Join(t.TempDir(), "rulesets")
	if err := os.MkdirAll(packaged, 0700); err != nil {
		t.Fatal(err)
	}
	manifestData, err := os.ReadFile(filepath.Join("bundled", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest testBundledManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatal(err)
	}
	var openAIURL string
	for _, item := range manifest.RuleSets {
		if item.ID == "openai" {
			openAIURL = item.URL
		}
	}
	m := NewWithBundledDir(root, packaged)
	if err := m.SyncCustom([]spec.RuleSet{{ID: "openai", Name: "OpenAI", URL: openAIURL}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"geosite-cn", "openai"} {
		if _, err := m.Load(id); err != nil {
			t.Fatalf("embedded fallback for %s failed: %v", id, err)
		}
	}
	for _, item := range m.List() {
		if item.ID == "geosite-cn" || item.ID == "openai" {
			if item.Status != "ready" || item.UpdatedAt != 0 || item.SizeBytes <= 0 {
				t.Fatalf("bundled metadata for %s = %+v", item.ID, item)
			}
		}
	}

	packagedFile := fixtureSRS(t, "packaged.example")
	writeFixture(t, filepath.Join(packaged, "geosite-cn.srs"), packagedFile)
	loaded, err := m.Load("geosite-cn")
	if err != nil || !loaded.Rules[0].DefaultOptions.DomainMatcher.Match("packaged.example") {
		t.Fatalf("packaged fallback was not selected: %v", err)
	}

	cacheFile := fixtureSRS(t, "cached.example")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "geosite-cn.srs"), cacheFile)
	loaded, err = m.Load("geosite-cn")
	if err != nil || !loaded.Rules[0].DefaultOptions.DomainMatcher.Match("cached.example") {
		t.Fatalf("user cache did not take precedence: %v", err)
	}
	writeFixture(t, filepath.Join(root, "geosite-cn.srs"), []byte("damaged"))
	if _, err := m.Load("geosite-cn"); err == nil {
		t.Fatal("corrupt user cache was hidden by a bundled fallback")
	}
	if status := findInfo(m.List(), "geosite-cn").Status; status != "invalid" {
		t.Fatalf("corrupt user cache status = %s", status)
	}

	if err := m.SyncCustom([]spec.RuleSet{{ID: "openai", Name: "Private OpenAI", URL: "https://example.com/private.srs"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Load("openai"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("same ID with a different URL used community bundle: %v", err)
	}
}

func findInfo(items []Info, id string) Info {
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	return Info{}
}

func TestListBundledExactDigestSeedsValidationCache(t *testing.T) {
	m := NewWithBundledDir(filepath.Join(t.TempDir(), "cache"), "")
	item := Catalog()[0]
	entry, ok := bundledEntryFor(item.ID)
	if !ok {
		t.Fatal("bundled entry missing")
	}
	data, err := bundledFiles.ReadFile("bundled/" + item.ID + ".srs")
	if err != nil {
		t.Fatal(err)
	}
	if status, size := m.inspectBundledData(item.ID, data, entry); status != "ready" || size != int64(len(data)) {
		t.Fatalf("exact manifest data = %s, %d", status, size)
	}
	if _, err := m.checkedContents(item.ID, data, false); err != nil {
		t.Fatalf("manifest digest did not seed verified cache: %v", err)
	}
	if got := m.metaCache[item.ID]; !got.valid || got.version != srsValidationVersion || got.digest != sha256.Sum256(data) {
		t.Fatal("exact digest cache identity not stored")
	}
}

func TestListBundledDigestMismatchDoesNotFastPath(t *testing.T) {
	item := Catalog()[0]
	data, err := bundledFiles.ReadFile("bundled/" + item.ID + ".srs")
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := bundledEntryFor(item.ID)
	entry.SHA256 = "00" + entry.SHA256[2:]
	m := New(t.TempDir())
	if status, _ := m.inspectBundledData(item.ID, data, entry); status != "ready" {
		t.Fatalf("valid nonmatching bytes status = %q", status)
	}
	if got := m.metaCache[item.ID]; got.digest != sha256.Sum256(data) || !got.valid {
		t.Fatal("digest mismatch was not fully validated and cached")
	}
	bad := bytes.Clone(data)
	bad[len(bad)-1] ^= 0xff
	if status, _ := m.inspectBundledData(item.ID, bad, entry); status != "invalid" {
		t.Fatalf("invalid nonmatching bytes status = %q", status)
	}
}

func BenchmarkListBundledColdHot(b *testing.B) {
	root := filepath.Join(b.TempDir(), "cache")
	for _, mode := range []string{"cold", "hot"} {
		b.Run(mode, func(b *testing.B) {
			m := NewWithBundledDir(root, "")
			if mode == "hot" {
				m.List()
			}
			b.ResetTimer()
			for range b.N {
				if mode == "cold" {
					m.mu.Lock()
					m.metaCache = make(map[string]srsMetaCache)
					m.mu.Unlock()
				}
				m.List()
			}
		})
	}
}

func BenchmarkListCachedSRSColdHot(b *testing.B) {
	root := b.TempDir()
	data, err := bundledFiles.ReadFile("bundled/geosite-cn.srs")
	if err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "geosite-cn.srs"), data, 0600); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"cold", "hot"} {
		b.Run(mode, func(b *testing.B) {
			m := New(root)
			if mode == "hot" {
				m.List()
			}
			b.ResetTimer()
			for range b.N {
				if mode == "cold" {
					m.mu.Lock()
					m.metaCache = make(map[string]srsMetaCache)
					m.mu.Unlock()
				}
				m.List()
			}
		})
	}
}
