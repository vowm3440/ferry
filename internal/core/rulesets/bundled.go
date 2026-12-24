package rulesets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/sagernet/sing-box/option"
)

//go:embed bundled/*.srs bundled/manifest.json
var bundledFiles embed.FS

type bundledManifest struct {
	RuleSets []bundledEntry `json:"ruleSets"`
}

type bundledEntry struct {
	ID            string `json:"id"`
	URL           string `json:"url"`
	SourceProject string `json:"sourceProject"`
	SHA256        string `json:"sha256"`
	SizeBytes     int64  `json:"sizeBytes"`
	SourceLicense string `json:"sourceLicense"`
}

var (
	bundledOnce sync.Once
	bundledByID map[string]bundledEntry
	bundledErr  error
)

// NewWithBundled enables packaged and embedded rule-set fallbacks. The packaged
// directory is resolved beside the executable for portable and installed runs.
func NewWithBundled(root string) *Manager {
	executable, err := os.Executable()
	if err != nil {
		return NewWithBundledDir(root, "")
	}
	return NewWithBundledDir(root, filepath.Join(filepath.Dir(executable), "rulesets"))
}

// NewWithBundledDir enables the embedded fallback and an optional packaged
// directory, which is normally <executable directory>/rulesets.
func NewWithBundledDir(root, packagedDir string) *Manager {
	m := New(root)
	m.bundledFallback = true
	if filepath.IsAbs(packagedDir) && filepath.Clean(packagedDir) == packagedDir {
		m.bundledDir = packagedDir
	}
	return m
}

func bundledEntryFor(id string) (bundledEntry, bool) {
	bundledOnce.Do(loadBundledManifest)
	entry, ok := bundledByID[id]
	return entry, ok
}

func loadBundledManifest() {
	data, err := bundledFiles.ReadFile("bundled/manifest.json")
	if err != nil {
		bundledErr = err
		return
	}
	var manifest bundledManifest
	if err = json.Unmarshal(data, &manifest); err != nil {
		bundledErr = err
		return
	}
	bundledByID = make(map[string]bundledEntry, len(manifest.RuleSets))
	for _, item := range manifest.RuleSets {
		if item.ID == "" || item.URL == "" || item.SHA256 == "" || item.SizeBytes <= 0 {
			bundledErr = errors.New("invalid bundled rule-set manifest")
			bundledByID = nil
			return
		}
		if _, exists := bundledByID[item.ID]; exists {
			bundledErr = errors.New("duplicate bundled rule-set manifest entry")
			bundledByID = nil
			return
		}
		bundledByID[item.ID] = item
	}
}

func (m *Manager) loadBundled(item Info) (option.PlainRuleSet, error) {
	plain, _, err := m.loadBundledSnapshot(item)
	return plain, err
}

func (m *Manager) loadBundledSnapshot(item Info) (option.PlainRuleSet, [sha256.Size]byte, error) {
	data, err := m.bundledData(item)
	if err != nil {
		return option.PlainRuleSet{}, [sha256.Size]byte{}, err
	}
	plain, err := m.checkedContents(item.ID, data, true)
	return plain, sha256.Sum256(data), err
}

func (m *Manager) bundledData(item Info) ([]byte, error) {
	if !m.bundledFallback {
		return nil, os.ErrNotExist
	}
	entry, ok := bundledEntryFor(item.ID)
	if bundledErr != nil {
		return nil, bundledErr
	}
	if !ok || !bundledIdentityMatches(item, entry) {
		return nil, os.ErrNotExist
	}
	if data, err := m.readPackaged(item.ID); err == nil {
		if _, err := m.checkedContents(item.ID, data, false); err == nil {
			return data, nil
		}
	}
	data, err := bundledFiles.ReadFile("bundled/" + item.ID + ".srs")
	if err != nil {
		return nil, err
	}
	if _, err := m.checkedContents(item.ID, data, false); err != nil {
		return nil, err
	}
	return data, nil
}

func (m *Manager) inspectBundled(item Info) (string, int64, int64) {
	if !m.bundledFallback {
		return "missing", 0, 0
	}
	entry, ok := bundledEntryFor(item.ID)
	if bundledErr != nil || !ok || !bundledIdentityMatches(item, entry) {
		return "missing", 0, 0
	}
	if data, err := m.readPackaged(item.ID); err == nil {
		if status, size := m.inspectBundledData(item.ID, data, entry); status == "ready" {
			return status, size, 0
		}
	}
	data, err := bundledFiles.ReadFile("bundled/" + item.ID + ".srs")
	if err != nil {
		return "missing", 0, 0
	}
	if status, size := m.inspectBundledData(item.ID, data, entry); status != "" {
		return status, size, 0
	}
	return "invalid", 0, 0
}

func (m *Manager) inspectBundledData(id string, data []byte, entry bundledEntry) (string, int64) {
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) == entry.SHA256 {
		m.rememberValid(id, data)
		return "ready", int64(len(data))
	}
	if _, err := m.checkedContents(id, data, false); err != nil {
		return "invalid", 0
	}
	return "ready", int64(len(data))
}

func bundledIdentityMatches(item Info, entry bundledEntry) bool {
	if !item.Custom {
		return item.ID == entry.ID
	}
	return item.URL == entry.URL
}

func (m *Manager) readPackaged(id string) ([]byte, error) {
	if m.bundledDir == "" {
		return nil, os.ErrNotExist
	}
	root, err := openCacheRoot(m.bundledDir, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, _, err := readCacheFile(root, id+".srs")
	return data, err
}
