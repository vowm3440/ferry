//go:build !windows

package wintrust

import (
	"os"
	"path/filepath"
)

// Open supplies read-only inspection on non-Windows platforms.
func Open(path string) (*VerifiedFile, error) {
	clean := filepath.Clean(path)
	real, err := filepath.EvalSymlinks(clean)
	if err != nil || !filepath.IsAbs(clean) || real != clean {
		return nil, ErrUnsafeFile
	}
	file, err := os.Open(clean)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, ErrUnsafeFile
	}
	return &VerifiedFile{finalPath: clean, reader: file, size: info.Size(), release: &fileRelease{close: file.Close}}, nil
}

// OpenFile matches Open on non-Windows platforms.
func OpenFile(path string) (*VerifiedFile, error) { return Open(path) }

func verifyNative(string, []spkiPin) (*VerifiedFile, error) {
	return nil, ErrUnsupported
}

type DirectoryLock struct{ dir *os.File }

func (lock *DirectoryLock) Close() error { return lock.dir.Close() }

func PrivateStageDirectory(path string, create bool) (*DirectoryLock, error) {
	if !filepath.IsAbs(path) {
		return nil, ErrUnsafeFile
	}
	if create {
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
	}
	final, err := filepath.EvalSymlinks(path)
	if err != nil || final != filepath.Clean(path) {
		return nil, ErrUnsafeFile
	}
	dir, err := os.Open(final)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat()
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		dir.Close()
		return nil, ErrUnsafeFile
	}
	return &DirectoryLock{dir}, nil
}
