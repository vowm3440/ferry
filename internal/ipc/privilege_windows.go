//go:build windows

package ipc

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func enableProcessPrivilege(name string) error {
	var token windows.Token
	err := windows.OpenProcessToken(
		windows.CurrentProcess(),
		windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY,
		&token,
	)
	if err != nil {
		return err
	}
	defer token.Close()
	utf16Name, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	var luid windows.LUID
	if err := windows.LookupPrivilegeValue(nil, utf16Name, &luid); err != nil {
		return err
	}
	tp := windows.Tokenprivileges{
		PrivilegeCount: 1,
		Privileges: [1]windows.LUIDAndAttributes{
			{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED},
		},
	}
	return windows.AdjustTokenPrivileges(token, false, &tp, 0, nil, nil)
}

func takeAdminOwnership(target string) error {
	_ = enableProcessPrivilege("SeTakeOwnershipPrivilege")
	_ = enableProcessPrivilege("SeRestorePrivilege")
	adminSID, err := windows.StringToSid(sidAdministrators)
	if err != nil {
		return errors.New("无法解析管理员组标识")
	}
	err = windows.SetNamedSecurityInfo(
		target,
		windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION,
		adminSID, nil, nil, nil,
	)
	if err != nil {
		return errors.New("无法将受保护路径所有者设为管理员组")
	}
	return nil
}

func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	clean := filepath.Clean(target)
	if !filepath.IsAbs(clean) {
		return errors.New("目标文件路径无效")
	}
	tmp, err := os.CreateTemp(filepath.Dir(clean), ".ferry-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, clean); err != nil {
		return err
	}
	cleanup = false
	return nil
}
