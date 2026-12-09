//go:build windows

package wintrust

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errStageACL = errors.New("更新暂存目录的所有者或访问控制权限不安全")

// PrivateStageDirectory pins the complete ancestor chain and checks ownership
// on its handles. The leaf must be private to this user and administrators.
// New directories receive their protected DACL atomically at creation.
func PrivateStageDirectory(path string, create bool) (*DirectoryLock, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		return nil, errStageACL
	}
	sid := user.User.Sid.String()
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return nil, errStageACL
	}
	policy := directoryPolicy{check: func(h windows.Handle, leaf bool) error {
		return checkStageOwner(h, sid, leaf, func() error {
			if !create {
				return errStageACL
			}
			return protectExistingStage(path, sd)
		})
	}}
	if create {
		policy.create = func(path string) error {
			name, err := windows.UTF16PtrFromString(path)
			if err != nil {
				return err
			}
			sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
			return windows.CreateDirectory(name, &sa)
		}
	}
	return lockDirectories(path, &policy)
}

func checkStageOwner(h windows.Handle, user string, leaf bool, protect func() error) error {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return errStageACL
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !trustedStageSID(owner, user) {
		return errStageACL
	}
	if !leaf {
		return nil
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount == 0 {
		return errStageACL
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(dacl, i, &ace) != nil || ace == nil {
			return errStageACL
		}
		switch ace.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
			if !trustedStageSID(sid, user) {
				return errStageACL
			}
		default:
			return errStageACL
		}
	}
	control, _, err := sd.Control()
	if err != nil {
		return errStageACL
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return protect()
	}
	return nil
}

// The parent and leaf are pinned, and the existing owner and ACEs have
// passed inspection. Migrate an older private but inherited staging DACL.
func protectExistingStage(path string, descriptor *windows.SECURITY_DESCRIPTOR) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return errStageACL
	}
	h, err := windows.CreateFile(name, windows.WRITE_DAC|windows.READ_CONTROL|windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return errStageACL
	}
	defer windows.CloseHandle(h)
	acl, _, err := descriptor.DACL()
	if err != nil || acl == nil {
		return errStageACL
	}
	return windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func trustedStageSID(sid *windows.SID, user string) bool {
	return sid.String() == user || sid.IsWellKnown(windows.WinLocalSystemSid) ||
		sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		sid.String() == "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
}
