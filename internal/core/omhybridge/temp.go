package omhybridge

import (
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ferry/internal/wintrust"
)

const runPrefix = "omhy-"
const maxClients = 16

var (
	errPrivate = errors.New("无法安全创建 oh-my-hysteria 私有临时配置")
	errCleanup = errors.New("无法清理 oh-my-hysteria 临时配置")
)

type runDir struct {
	path       string
	restricted bool
	root       *wintrust.DirectoryLock
	lock       io.Closer
}

func newRunDir(restricted bool) (*runDir, error) {
	base := tempRoot()
	root, err := openPrivateRoot(base)
	if err != nil {
		return nil, errPrivate
	}
	if err = sweep(base); err != nil {
		root.Close()
		return nil, err
	}
	path := filepath.Join(base, runPrefix+rand.Text())
	if err = createPrivateDir(path, restricted); err != nil {
		root.Close()
		return nil, errPrivate
	}
	lock, err := lockRunDir(path)
	if err != nil {
		os.Remove(path)
		root.Close()
		return nil, errPrivate
	}
	return &runDir{path: path, restricted: restricted, root: root, lock: lock}, nil
}

func configPath(dir string, i int) string {
	return filepath.Join(dir, "omhy-"+strconv.Itoa(i)+".yaml")
}

func (d *runDir) write(i int, data []byte) (string, error) {
	path := configPath(d.path, i)
	file, err := createPrivateFile(path, d.restricted)
	if err != nil {
		return "", errPrivate
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		os.Remove(path)
		return "", errPrivate
	}
	return path, nil
}

func (d *runDir) close() error {
	if d == nil {
		return nil
	}
	err := removeRun(d.path, d.lock)
	if d.root.Close() != nil {
		return errCleanup
	}
	return err
}

// Remove only the files we can have created. Never descend through a link or
// recursively remove an unexpected directory, even in the private root.
func removeRun(path string, lock io.Closer) error {
	var result error
	for i := range maxClients {
		if err := os.Remove(configPath(path, i)); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errCleanup
		}
	}
	if err := lock.Close(); os.Remove(path) != nil || err != nil {
		result = errCleanup
	}
	return result
}

// SweepStaleTempDirs skips locked clients. Only empty directories get a
// grace period for the brief window between creation and locking.
func SweepStaleTempDirs() error {
	base := tempRoot()
	root, err := openPrivateRoot(base)
	if err != nil {
		return errPrivate
	}
	defer root.Close()
	return sweep(base)
}

func sweep(base string) error {
	entries, err := os.ReadDir(base)
	if err != nil {
		return errCleanup
	}
	cutoff := time.Now().Add(-time.Minute)
	var result error
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), runPrefix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(base, e.Name())
		lock, err := lockRunDir(path)
		if err != nil {
			continue
		}
		if info.ModTime().After(cutoff) {
			files, err := os.ReadDir(path)
			if err != nil || len(files) == 0 {
				lock.Close()
				continue
			}
		}
		if removeRun(path, lock) != nil {
			result = errCleanup
		}
	}
	return result
}
