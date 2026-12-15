//go:build windows

package winsvc

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"ferry/internal/ipc"
	"ferry/internal/wintrust"
	"ferry/internal/xraypin"
	"golang.org/x/sys/windows"
)

type fileChange struct {
	live, candidate, backup string
	saved, installed        bool
}
type serviceFiles struct {
	dir                        string
	paths                      ipc.InstallPaths
	changes                    []fileChange
	applyAccess, restoreAccess func() error
	accessChanged              bool
	originalAccess             string
}

func prepareFiles(paths ipc.InstallPaths, remove, remediate bool, sid, core, gui, installedGUI string) (*serviceFiles, error) {
	dir, err := os.MkdirTemp(paths.ServiceDir, ".maintenance-")
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	if err := ipc.ProtectDataDir(dir); err != nil {
		return nil, err
	}
	if err := ipc.VerifyInstallTree(dir); err != nil {
		return nil, err
	}
	f := &serviceFiles{dir: dir, paths: paths}
	if err := f.planFiles(remove, remediate, sid, core, gui, installedGUI); err != nil {
		return nil, err
	}
	keep = true
	return f, nil
}

func serviceOMHYPath(paths ipc.InstallPaths) string {
	return filepath.Join(paths.ServiceDir, xraypin.BundledOMHYFilename)
}

func (f *serviceFiles) planFiles(remove, remediate bool, sid, core, gui, installedGUI string) error {
	staged := ipc.InstallPaths{DataDir: f.dir, ServiceDir: filepath.Join(f.dir, "new"), ClientAuthDir: filepath.Join(f.dir, "client")}
	staged.ServiceCorePath = filepath.Join(staged.ServiceDir, "ferry-core.exe")
	staged.ServiceMetaPath = filepath.Join(staged.ServiceDir, "service-meta.json")
	staged.ClientAuthPath = filepath.Join(staged.ClientAuthDir, "auth.json")
	hasOMHY := false
	if !remove {
		var err error
		hasOMHY, err = f.prepareInstallStage(staged, sid, core, gui, installedGUI)
		if err != nil {
			return err
		}
	}
	f.changes = f.plannedChanges(staged, remove, hasOMHY)
	return f.verifyLiveChanges(remove, remediate, sid)
}

func (f *serviceFiles) prepareInstallStage(staged ipc.InstallPaths, sid, core, gui, installedGUI string) (bool, error) {
	hasOMHY, err := stageCandidate(staged, sid, core, gui, installedGUI)
	if err != nil {
		return false, err
	}
	sd, err := windows.GetNamedSecurityInfo(f.paths.ClientAuthDir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	f.originalAccess = sd.String()
	if f.originalAccess == "" {
		return false, errors.New("无法备份服务凭据目录权限")
	}
	f.applyAccess = func() error {
		return setDirectoryDACL(f.paths.ClientAuthDir, "D:P(A;OICI;GA;;;SY)(A;OICI;GA;;;BA)(A;OICI;GR;;;"+sid+")")
	}
	f.restoreAccess = func() error { return setDirectoryDACL(f.paths.ClientAuthDir, f.originalAccess) }
	return hasOMHY, nil
}

func (f *serviceFiles) plannedChanges(staged ipc.InstallPaths, remove, hasOMHY bool) []fileChange {
	changes := []fileChange{
		{live: f.paths.ServiceCorePath, candidate: staged.ServiceCorePath, backup: filepath.Join(f.dir, "old-core")},
		{live: f.paths.ServiceMetaPath, candidate: staged.ServiceMetaPath, backup: filepath.Join(f.dir, "old-meta")},
		{live: f.paths.ClientAuthPath, candidate: staged.ClientAuthPath, backup: filepath.Join(f.dir, "old-auth")},
	}
	if remove {
		changes = append(changes,
			fileChange{live: serviceOMHYPath(f.paths), backup: filepath.Join(f.dir, "old-omhy")},
			fileChange{live: filepath.Join(f.paths.DataDir, "cache.db"), backup: filepath.Join(f.dir, "old-cache")},
		)
	} else if hasOMHY {
		changes = append(changes, fileChange{
			live:      serviceOMHYPath(f.paths),
			candidate: serviceOMHYPath(staged),
			backup:    filepath.Join(f.dir, "old-omhy"),
		})
	}
	return changes
}

func (f *serviceFiles) verifyLiveChanges(remove, remediate bool, sid string) error {
	for i := range f.changes {
		change := &f.changes[i]
		if remove {
			change.candidate = ""
		}
		if file, err := os.Lstat(change.live); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return err
		} else if !file.Mode().IsRegular() {
			return errors.New("服务文件类型无效")
		}
		if err := verifyOrRepairLiveFile(change.live, f.paths, sid, remediate); err != nil {
			return err
		}
	}
	return nil
}

func verifyOrRepairLiveFile(path string, paths ipc.InstallPaths, sid string, remediate bool) error {
	if err := ipc.VerifyInstallTree(path); err == nil || !remediate {
		return err
	}
	if err := ipc.ProtectAdminFile(path); err != nil {
		return err
	}
	if sid != "" && (path == paths.ServiceCorePath || path == paths.ClientAuthPath || path == serviceOMHYPath(paths)) {
		if err := ipc.ProtectClientReadFile(path, sid); err != nil {
			return err
		}
	}
	return ipc.VerifyInstallTree(path)
}

func protectServiceBinary(path, sid string) error {
	if err := ipc.ProtectAdminFile(path); err != nil {
		return err
	}
	return ipc.ProtectClientReadFile(path, sid)
}

func stageCandidate(p ipc.InstallPaths, sid, core, gui, installedGUI string) (bool, error) {
	guiHash, guiPath, release, err := ipc.HashFileLocked(gui)
	if err != nil {
		return false, err
	}
	defer release()
	if installedGUI != "" {
		// Bind the payload's hash to the permanent path under the pinned install directory.
		guiPath = installedGUI
	}
	if err := ipc.ProtectDataDir(p.ServiceDir); err != nil {
		return false, err
	}
	if err := copyFileAtomic(core, p.ServiceCorePath); err != nil {
		return false, err
	}
	if err := protectServiceBinary(p.ServiceCorePath, sid); err != nil {
		return false, err
	}
	hasOMHY, err := stageBundledOMHYWith(core, serviceOMHYPath(p), sid, xraypin.BundledOMHYSHA256, protectServiceBinary)
	if err != nil {
		return false, err
	}
	if err := stageServiceCredentials(p, sid, guiPath, guiHash); err != nil {
		return false, err
	}
	return hasOMHY, nil
}

func stageServiceCredentials(p ipc.InstallPaths, sid, guiPath, guiHash string) error {
	digest, _, closeCore, err := ipc.HashFileLocked(p.ServiceCorePath)
	if err != nil {
		return err
	}
	defer closeCore()
	token, err := ipc.GenerateServiceToken()
	if err != nil {
		return err
	}
	meta := ipc.ServiceMeta{AuthorizedUserSID: sid, GUIExePath: guiPath, GUIExeSHA256: guiHash, CoreExeSHA256: digest, Token: token}
	if err := ipc.WriteServiceAuthFiles(p, meta); err != nil {
		return err
	}
	back, err := ipc.ReadServiceMeta(p.ServiceMetaPath)
	if err != nil || back != meta {
		return errors.New("暂存服务元数据校验失败")
	}
	auth, err := ipc.ReadClientAuth(p.ClientAuthPath)
	if err != nil || auth.Token != token || auth.CoreExeSHA256 != digest || auth.GUIExeSHA256 != guiHash || auth.GUIExePath != guiPath {
		return errors.New("暂存客户端凭据校验失败")
	}
	return nil
}

func stageBundledOMHYWith(srcCore, dstPath, sid, expectedSHA256 string, protect func(path, sid string) error) (bool, error) {
	src := filepath.Join(filepath.Dir(srcCore), xraypin.BundledOMHYFilename)
	info, err := os.Lstat(src)
	if os.IsNotExist(err) || (err == nil && !info.Mode().IsRegular()) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	digest, err := copyFileDigest(src, dstPath)
	if err != nil {
		return false, err
	}
	if subtle.ConstantTimeCompare([]byte(digest), []byte(expectedSHA256)) != 1 {
		_ = os.Remove(dstPath)
		return false, nil
	}
	if protect != nil {
		if err := protect(dstPath, sid); err != nil {
			_ = os.Remove(dstPath)
			return false, err
		}
	}
	return true, nil
}

func copyFileAtomic(src, dst string) error {
	_, err := copyFileDigest(src, dst)
	return err
}

func copyFileDigest(src, dst string) (string, error) {
	if !filepath.IsAbs(src) || !filepath.IsAbs(dst) {
		return "", errors.New("程序路径无效")
	}
	in, err := wintrust.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), ".core-")
	if err != nil {
		return "", err
	}
	defer os.Remove(out.Name())
	hash := sha256.New()
	n, copyErr := in.CopyTo(io.MultiWriter(out, hash), 256<<20)
	if err := errors.Join(copyErr, out.Sync(), out.Close()); err != nil {
		return "", err
	}
	if n == 0 {
		return "", errors.New("暂存程序为空")
	}
	return hex.EncodeToString(hash.Sum(nil)), os.Rename(out.Name(), dst)
}

func (f *serviceFiles) publish() error {
	for i := range f.changes {
		c := &f.changes[i]
		if err := moveServiceFile(c.live, c.backup); err == nil {
			c.saved = true
		} else if !os.IsNotExist(err) {
			return err
		}
		if c.candidate != "" {
			if err := moveServiceFile(c.candidate, c.live); err != nil {
				return err
			}
			c.installed = true
		}
	}
	if f.applyAccess != nil {
		f.accessChanged = true
		return f.applyAccess()
	}
	return nil
}

func (f *serviceFiles) restore() error {
	var result error
	for i := len(f.changes) - 1; i >= 0; i-- {
		c := &f.changes[i]
		if c.saved {
			result = errors.Join(result, moveServiceFile(c.backup, c.live))
		} else if c.installed {
			result = errors.Join(result, os.Remove(c.live))
		}
	}
	if f.accessChanged {
		result = errors.Join(result, f.restoreAccess())
	}
	return result
}

func moveServiceFile(src, dst string) error {
	for i := 0; ; i++ {
		err := os.Rename(src, dst)
		if i >= 10 || (!errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func setDirectoryDACL(path, descriptor string) error {
	sd, err := windows.SecurityDescriptorFromString(descriptor)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil {
		return errors.New("无法恢复服务凭据目录权限")
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	flags := windows.SECURITY_INFORMATION(windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if control&windows.SE_DACL_PROTECTED != 0 {
		flags = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, flags, nil, nil, dacl, nil)
}
