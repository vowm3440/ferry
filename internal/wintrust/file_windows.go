//go:build windows

package wintrust

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

type lockedFile struct {
	handle    windows.Handle
	reader    *os.File
	parents   *DirectoryLock
	size      int64
	finalPath string
	identity  FileIdentity
}

func openLockedFile(path string) (*lockedFile, error) {
	return openLockedFileWith(path, true)
}

func openLockedFileWith(path string, pinAncestors bool) (*lockedFile, error) {
	path = filepath.Clean(path)
	if !localDiskPath(path) {
		return nil, ErrUnsafeFile
	}
	var parents *DirectoryLock
	if pinAncestors {
		var err error
		parents, err = lockDirectories(filepath.Dir(path), nil)
		if err != nil {
			return nil, err
		}
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, errors.Join(ErrFileAccess, parents.Close())
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	if err != nil {
		return nil, errors.Join(ErrFileAccess, parents.Close())
	}
	file := &lockedFile{handle: handle, reader: os.NewFile(uintptr(handle), path), parents: parents}
	if err := file.readIdentity(); err != nil {
		return nil, joinCleanup(err, file.close())
	}
	if !sameLongPath(path, file.finalPath) {
		return nil, errors.Join(ErrUnsafeFile, file.close())
	}
	return file, nil
}

func (file *lockedFile) readIdentity() error {
	kind, err := windows.GetFileType(file.handle)
	if err != nil || kind != windows.FILE_TYPE_DISK {
		return ErrUnsafeFile
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(file.handle, &info); err != nil {
		return ErrFileAccess
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		return ErrUnsafeFile
	}
	file.identity = FileIdentity{VolumeSerialNumber: info.VolumeSerialNumber,
		Index: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}
	file.size = int64(info.FileSizeHigh)<<32 | int64(info.FileSizeLow)
	file.finalPath, err = finalPath(file.handle)
	return err
}

func finalPath(handle windows.Handle) (string, error) {
	buffer := make([]uint16, windows.MAX_LONG_PATH)
	length, err := windows.GetFinalPathNameByHandle(handle, &buffer[0], uint32(len(buffer)), 0)
	if err != nil || length == 0 || length >= uint32(len(buffer)) {
		return "", ErrFileAccess
	}
	path := windows.UTF16ToString(buffer[:length])
	if strings.HasPrefix(path, `\\?\UNC\`) {
		return `\\` + path[len(`\\?\UNC\`):], nil
	}
	return strings.TrimPrefix(path, `\\?\`), nil
}

func (file *lockedFile) close() error {
	return errors.Join(file.reader.Close(), file.parents.Close())
}
