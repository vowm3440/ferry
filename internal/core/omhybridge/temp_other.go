//go:build !windows

package omhybridge

import (
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"ferry/internal/wintrust"
	"golang.org/x/sys/unix"
)

func tempRoot() string { return filepath.Join(os.TempDir(), "ferry-omhy-"+strconv.Itoa(os.Getuid())) }

func openPrivateRoot(path string) (*wintrust.DirectoryLock, error) {
	root, err := wintrust.PrivateStageDirectory(path, true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil || int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		root.Close()
		return nil, errPrivate
	}
	return root, nil
}

func createPrivateDir(path string, _ bool) error { return os.Mkdir(path, 0700) }
func createPrivateFile(path string, _ bool) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}

func lockRunDir(path string) (io.Closer, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
