//go:build windows

package ipc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// FILE_DELETE_CHILD is the directory-specific right to remove children.
const fileDeleteChild = 0x0040

const unsafeWriteMask uint32 = windows.GENERIC_ALL | windows.GENERIC_WRITE |
	windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_ATTRIBUTES |
	windows.FILE_WRITE_EA | fileDeleteChild | windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER

const (
	sidSystem           = "S-1-5-18"
	sidAdministrators   = "S-1-5-32-544"
	sidCreatorOwner     = "S-1-3-0"
	sidTrustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
)

const (
	aceTypeAccessDenied               uint8 = 1
	aceTypeAccessDeniedObject         uint8 = 6
	aceTypeAccessDeniedCallback       uint8 = 10
	aceTypeAccessDeniedCallbackObject uint8 = 12
)

// VerifyInstallTree ensures the directory and its ancestors up to ProgramData
// have no reparse points, are owned by a privileged principal, and grant no
// write/delete/ACL rights to non-privileged users.
func VerifyInstallTree(dir string) error {
	clean := filepath.Clean(dir)
	if !filepath.IsAbs(clean) {
		return errors.New("受保护目录必须为绝对路径")
	}
	if err := checkNoReparseChain(clean); err != nil {
		return err
	}
	stopRoot, _ := windows.KnownFolderPath(windows.FOLDERID_ProgramData, windows.KF_FLAG_DEFAULT)
	return verifyInstallTreeChain(clean, stopRoot, readFileSecurityDescriptor)
}

func readFileSecurityDescriptor(path string) (*windows.SECURITY_DESCRIPTOR, error) {
	flags := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION)
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, flags)
	if err != nil || sd == nil {
		return nil, errors.New("无法读取受保护目录安全描述符")
	}
	return sd, nil
}

func verifyInstallTreeChain(dir, stopRoot string, readSD func(string) (*windows.SECURITY_DESCRIPTOR, error)) error {
	current := filepath.Clean(dir)
	cleanStop := ""
	if stopRoot != "" {
		cleanStop = filepath.Clean(stopRoot)
	}
	for depth := 0; depth < 64; depth++ {
		sd, err := readSD(current)
		if err != nil {
			return err
		}
		if err := verifySecurityDescriptor(sd); err != nil {
			return err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		if cleanStop != "" && strings.EqualFold(parent, cleanStop) {
			stopSD, err := readSD(parent)
			if err != nil {
				return err
			}
			return verifyPrivilegedOwner(stopSD)
		}
		if filepath.Dir(parent) == parent {
			return nil
		}
		current = parent
	}
	return errors.New("受保护目录层级过深")
}

func checkNoReparseChain(target string) error {
	current := target
	for {
		utf16, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return errors.New("目录路径无效")
		}
		attrs, err := windows.GetFileAttributes(utf16)
		if err != nil {
			return errors.New("受保护目录不存在或不可访问")
		}
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return errors.New("拒绝包含符号链接或目录联接的受保护路径")
		}
		parent := filepath.Dir(current)
		if parent == current {
			return nil
		}
		current = parent
	}
}

func verifyPrivilegedOwner(sd *windows.SECURITY_DESCRIPTOR) error {
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !isPrivilegedSID(owner.String()) {
		return errors.New("受保护目录所有者不是受信任的系统或管理员账户")
	}
	return nil
}

func verifySecurityDescriptor(sd *windows.SECURITY_DESCRIPTOR) error {
	if err := verifyPrivilegedOwner(sd); err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("受保护目录缺少有效访问控制列表")
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil || ace == nil {
			return errors.New("无法解析受保护目录访问控制项")
		}
		if err := verifyACE(ace); err != nil {
			return err
		}
	}
	return nil
}

func verifyACE(ace *windows.ACCESS_ALLOWED_ACE) error {
	if isDenyAceType(ace.Header.AceType) {
		return nil
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
		return errors.New("受保护目录包含不受支持的访问控制项类型")
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	sidStr := sid.String()
	if sidStr == sidCreatorOwner && (ace.Header.AceFlags&windows.INHERIT_ONLY_ACE) != 0 {
		return nil
	}
	if !isPrivilegedSID(sidStr) && (uint32(ace.Mask)&unsafeWriteMask) != 0 {
		return errors.New("受保护目录对非特权账户开放了写入或修改权限")
	}
	return nil
}

func isDenyAceType(aceType uint8) bool {
	return aceType == aceTypeAccessDenied ||
		aceType == aceTypeAccessDeniedObject ||
		aceType == aceTypeAccessDeniedCallback ||
		aceType == aceTypeAccessDeniedCallbackObject
}

func isPrivilegedSID(sid string) bool {
	return sid == sidSystem || sid == sidAdministrators || sid == sidTrustedInstaller
}

// ProtectDataDir creates a service data directory if absent (rejecting reparse
// points), takes ownership for Administrators, and applies a protected DACL.
func ProtectDataDir(dir string) error {
	return applyProtectedDirSDDL(dir, "D:P(A;OICI;GA;;;SY)(A;OICI;GA;;;BA)")
}

// ProtectClientAuthDir grants SYSTEM/Administrators full control and the
// single authorized GUI user read-only access to retrieve the service IPC token.
func ProtectClientAuthDir(dir, authorizedUserSID string) error {
	sid, err := parseUserSID(authorizedUserSID)
	if err != nil {
		return err
	}
	return applyProtectedDirSDDL(dir, "D:P(A;OICI;GA;;;SY)(A;OICI;GA;;;BA)(A;OICI;GR;;;"+sid+")")
}

// ProtectAdminFile takes admin ownership and applies a SYSTEM/Administrators-only
// protected DACL to an existing file.
func ProtectAdminFile(filePath string) error {
	clean := filepath.Clean(filePath)
	if !filepath.IsAbs(clean) {
		return errors.New("目标文件路径无效")
	}
	if err := checkNoReparseChain(clean); err != nil {
		return err
	}
	if err := takeAdminOwnership(clean); err != nil {
		return err
	}
	return setProtectedDACL(clean, "D:P(A;;GA;;;SY)(A;;GA;;;BA)", "无法应用受保护文件访问控制列表")
}

// ProtectClientReadFile applies a protected DACL granting SYSTEM/Administrators
// full control and the single authorized GUI user read-only access to the file.
func ProtectClientReadFile(filePath, authorizedUserSID string) error {
	clean := filepath.Clean(filePath)
	if !filepath.IsAbs(clean) {
		return errors.New("目标文件路径无效")
	}
	if err := checkNoReparseChain(clean); err != nil {
		return err
	}
	sid, err := parseUserSID(authorizedUserSID)
	if err != nil {
		return err
	}
	sddl := "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GR;;;" + sid + ")"
	return setProtectedDACL(clean, sddl, "无法应用受保护文件访问控制列表")
}

func applyProtectedDirSDDL(dir, sddl string) error {
	clean := filepath.Clean(dir)
	if !filepath.IsAbs(clean) {
		return errors.New("数据目录路径无效")
	}
	if err := os.MkdirAll(clean, 0o700); err != nil {
		return errors.New("无法创建受保护数据目录")
	}
	if err := checkNoReparseChain(clean); err != nil {
		return err
	}
	if err := takeAdminOwnership(clean); err != nil {
		return err
	}
	return setProtectedDACL(clean, sddl, "无法应用受保护目录访问控制列表")
}

func setProtectedDACL(target, sddl, applyErrMsg string) error {
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return errors.New("无法构造受保护路径权限")
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("无法提取受保护路径权限")
	}
	flags := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION)
	if err := windows.SetNamedSecurityInfo(target, windows.SE_FILE_OBJECT, flags, nil, nil, dacl, nil); err != nil {
		return errors.New(applyErrMsg)
	}
	return nil
}
