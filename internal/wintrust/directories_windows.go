//go:build windows

package wintrust

import (
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// DirectoryLock pins each directory, starting at the volume root. Later
// pathname opens cannot be redirected through a renamed ancestor.
type DirectoryLock struct{ handles []windows.Handle }

// PinDirectory holds every existing directory against replacement and rejects
// reparse points for the lifetime of a local installation transaction.
func PinDirectory(path string) (*DirectoryLock, error) { return lockDirectories(path, nil) }

// FinalPath returns the canonical path to the pinned leaf.
func (lock *DirectoryLock) FinalPath() (string, error) {
	return finalPath(lock.handles[len(lock.handles)-1])
}

type directoryPolicy struct {
	create func(string) error
	check  func(windows.Handle, bool) error
}

func lockDirectories(path string, policy *directoryPolicy) (*DirectoryLock, error) {
	clean := filepath.Clean(path)
	if !localDiskPath(clean) {
		return nil, ErrUnsafeFile
	}
	var names []string
	for p := clean; ; p = filepath.Dir(p) {
		names = append(names, p)
		if p == filepath.Dir(p) {
			break
		}
	}
	lock := &DirectoryLock{}
	for i := len(names) - 1; i >= 0; i-- {
		h, err := openLocalDirectory(names[i], policy != nil)
		if errors.Is(err, windows.ERROR_PATH_NOT_FOUND) || errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			if policy != nil && policy.create != nil {
				if err = policy.create(names[i]); err == nil || errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
					h, err = openLocalDirectory(names[i], policy != nil)
				}
			}
		}
		if err != nil {
			return nil, errors.Join(err, lock.Close())
		}
		lock.handles = append(lock.handles, h)
		if policy != nil {
			if err := policy.check(h, i == 0); err != nil {
				return nil, errors.Join(err, lock.Close())
			}
		}
	}
	return lock, nil
}

func openLocalDirectory(path string, inspectSecurity bool) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, ErrUnsafeFile
	}
	// Deny directory rename/delete while allowing normal operations on its
	// children, including the downloader's atomic hard-link publication.
	access := uint32(windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES)
	if inspectSecurity {
		access |= windows.READ_CONTROL
	}
	h, err := windows.CreateFile(name, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &info)
	if err != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return 0, errors.Join(ErrUnsafeFile, windows.CloseHandle(h))
	}
	return h, nil
}

func localDiskPath(path string) bool {
	volume := filepath.VolumeName(path)
	if !filepath.IsAbs(path) || len(volume) != 2 || volume[1] != ':' || strings.Contains(path[2:], ":") {
		return false
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	if err != nil {
		return false
	}
	switch windows.GetDriveType(root) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK, windows.DRIVE_CDROM:
		return true
	}
	return false
}

func sameLongPath(path, final string) bool {
	if strings.EqualFold(path, final) {
		return true
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetLongPathName(name, &buffer[0], uint32(len(buffer)))
	return err == nil && n > 0 && n < uint32(len(buffer)) && strings.EqualFold(windows.UTF16ToString(buffer[:n]), final)
}

func (lock *DirectoryLock) Close() error {
	if lock == nil {
		return nil
	}
	var err error
	for i := len(lock.handles) - 1; i >= 0; i-- {
		err = errors.Join(err, windows.CloseHandle(lock.handles[i]))
	}
	lock.handles = nil
	return err
}
