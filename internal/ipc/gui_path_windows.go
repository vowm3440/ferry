//go:build windows

package ipc

import (
	"crypto/subtle"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

func resolveGUIImagePath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
	if err != nil {
		return "", err
	}
	parent, err = finalDirectoryPath(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(absolute)), nil
}

func finalDirectoryPath(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return "", errors.New("GUI 路径父目录无效")
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	length, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
	if err != nil || length == 0 || length >= uint32(len(buffer)) {
		return "", errors.New("无法解析 GUI 路径父目录")
	}
	final := windows.UTF16ToString(buffer[:length])
	return strings.TrimPrefix(final, "\\\\?\\"), nil
}

type guiMatch uint8

const (
	guiUnknown guiMatch = iota
	guiSame
	guiDifferent
)

func compareGUIPath(a, b string) guiMatch {
	resolvedA, errA := resolveGUIImagePath(a)
	resolvedB, errB := resolveGUIImagePath(b)
	if errA != nil || errB != nil {
		return guiUnknown
	}
	if equalCanonicalPath(resolvedA, resolvedB) {
		return guiSame
	}
	return guiDifferent
}

func compareGUIAuth(auth ClientAuth, path, digest string) guiMatch {
	// A different digest is conclusive even if the old directory no longer exists.
	if auth.GUIExeSHA256 != "" && subtle.ConstantTimeCompare([]byte(auth.GUIExeSHA256), []byte(digest)) != 1 {
		return guiDifferent
	}
	if auth.GUIExePath == "" {
		return guiSame
	}
	return compareGUIPath(auth.GUIExePath, path)
}

func authMatchesGUI(auth ClientAuth, path, digest string) bool {
	return compareGUIAuth(auth, path, digest) == guiSame
}

type guiFingerprintCache struct {
	mu           sync.Mutex
	path, digest string
}

var selfGUI guiFingerprintCache

func currentGUIFingerprint() (string, string, bool) {
	return selfGUI.load(os.Executable)
}

func (c *guiFingerprintCache) load(executable func() (string, error)) (string, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.digest == "" {
		exe, err := executable()
		if err != nil {
			return "", "", false
		}
		digest, path, release, err := HashFileLocked(exe)
		if err != nil {
			return "", "", false
		}
		_ = release()
		c.path, c.digest = path, digest
	}
	return c.path, c.digest, true
}
