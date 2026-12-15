package omhybridge

import (
	"io"
	"os"
	"path/filepath"
	"unsafe"

	"ferry/internal/wintrust"
	"golang.org/x/sys/windows"
)

func tempRoot() string { return filepath.Join(os.TempDir(), "ferry-omhy") }

func openPrivateRoot(path string) (*wintrust.DirectoryLock, error) {
	return wintrust.PrivateStageDirectory(path, true)
}

func privateAttributes(restricted bool) (*windows.SecurityAttributes, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := user.User.Sid.String()
	acl := "O:" + sid + "D:P(A;;FA;;;SY)(A;;FA;;;BA)"
	if !user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		acl += "(A;;FA;;;" + sid + ")"
	}
	if restricted {
		acl += "(A;;FR;;;RC)"
	}
	sd, err := windows.SecurityDescriptorFromString(acl)
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}, nil
}

func createPrivateDir(path string, restricted bool) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	sa, err := privateAttributes(restricted)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(name, sa)
}

func createPrivateFile(path string, restricted bool) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	sa, err := privateAttributes(restricted)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, sa, windows.CREATE_NEW, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// Omit delete sharing to pin the leaf. Exclusive write access also excludes
// any concurrent sweep while still allowing read-only directory inspection.
func lockRunDir(path string) (io.Closer, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	const fileAddFile = windows.FILE_WRITE_DATA // same bit for a directory
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|fileAddFile, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != windows.FILE_ATTRIBUTE_DIRECTORY {
		windows.CloseHandle(h)
		return nil, errPrivate
	}
	return os.NewFile(uintptr(h), path), nil
}
