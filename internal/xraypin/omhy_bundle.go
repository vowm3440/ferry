package xraypin

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	BundledOMHYVersion  = "v1.4.1"
	BundledOMHYFilename = "oh-my-hysteria.exe"
	BundledOMHYSHA256   = "00a61698ce8227aea6f6c0174ce3afbe9ab0ac4adead14968e32e170ede7d6bf"
)

type omhyCacheKey struct {
	path     string
	expected string
	fileOnly bool
}

type omhyCacheEntry struct {
	size      int64
	modTime   int64
	finalPath string
	ok        bool
}

var (
	omhyCacheMu sync.Mutex
	omhyCache   = map[omhyCacheKey]omhyCacheEntry{}
)

// ResolveBundledOMHY locates and verifies a bundled oh-my-hysteria.exe matching
// BundledOMHYSHA256 using full ancestor pinning (wintrust.Open). When dirs is
// omitted, it checks the directory of the current executable.
func ResolveBundledOMHY(dirs ...string) (string, bool) {
	return resolveBundledOMHY(BundledOMHYSHA256, false, dirs...)
}

// ResolveBundledOMHYFile locates and verifies a bundled oh-my-hysteria.exe
// without opening ancestor directories, for read-only GUI readiness checks of
// service-staged binaries under admin-only ProgramData directories.
func ResolveBundledOMHYFile(dirs ...string) (string, bool) {
	return resolveBundledOMHY(BundledOMHYSHA256, true, dirs...)
}

func resolveBundledOMHY(expectedSHA256 string, fileOnly bool, dirs ...string) (string, bool) {
	if len(dirs) == 0 {
		exe, err := os.Executable()
		if err != nil || exe == "" {
			return "", false
		}
		dirs = []string{filepath.Dir(exe)}
	}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		candidate := filepath.Join(dir, BundledOMHYFilename)
		if verified, ok := verifyBundledCandidate(candidate, expectedSHA256, fileOnly); ok {
			return verified, true
		}
	}
	return "", false
}

func verifyBundledCandidate(candidate, expectedSHA256 string, fileOnly bool) (string, bool) {
	clean, err := ValidatePath(candidate)
	if err != nil {
		return "", false
	}
	info, statErr := os.Lstat(clean)
	if statErr != nil {
		if os.IsNotExist(statErr) || !fileOnly {
			dropOMHYCache(clean, expectedSHA256, fileOnly)
			return "", false
		}
		verified, err := VerifyBinaryFile(clean, expectedSHA256)
		return verified, err == nil
	}
	if !info.Mode().IsRegular() {
		dropOMHYCache(clean, expectedSHA256, fileOnly)
		return "", false
	}
	key := omhyCacheKey{path: clean, expected: expectedSHA256, fileOnly: fileOnly}
	size, modTime := info.Size(), info.ModTime().UnixNano()
	if cached, hit := lookupOMHYCache(key, size, modTime); hit {
		return cached.finalPath, cached.ok
	}
	verified, err := verifyBundledOnce(clean, expectedSHA256, fileOnly)
	entry := omhyCacheEntry{size: size, modTime: modTime, finalPath: verified, ok: err == nil}
	storeOMHYCache(key, entry)
	return entry.finalPath, entry.ok
}

func verifyBundledOnce(clean, expectedSHA256 string, fileOnly bool) (string, error) {
	if fileOnly {
		return VerifyBinaryFile(clean, expectedSHA256)
	}
	return VerifyBinary(clean, expectedSHA256)
}

func lookupOMHYCache(key omhyCacheKey, size, modTime int64) (omhyCacheEntry, bool) {
	omhyCacheMu.Lock()
	defer omhyCacheMu.Unlock()
	entry, ok := omhyCache[key]
	if ok && entry.size == size && entry.modTime == modTime {
		return entry, true
	}
	return omhyCacheEntry{}, false
}

func storeOMHYCache(key omhyCacheKey, entry omhyCacheEntry) {
	omhyCacheMu.Lock()
	defer omhyCacheMu.Unlock()
	if len(omhyCache) >= 64 {
		clear(omhyCache)
	}
	omhyCache[key] = entry
}

func dropOMHYCache(path, expected string, fileOnly bool) {
	omhyCacheMu.Lock()
	defer omhyCacheMu.Unlock()
	delete(omhyCache, omhyCacheKey{path: path, expected: expected, fileOnly: fileOnly})
}
