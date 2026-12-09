//go:build windows

package winsvc

import (
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"ferry/internal/ipc"
	"golang.org/x/sys/windows"
)

type Checkpoints interface {
	Prepared() error
	Applied() error
}

func Install(sid, core, gui string) error { return Maintain("install-service", sid, core, gui, nil) }
func Repair(sid, core, gui string) error  { return Maintain("repair-service", sid, core, gui, nil) }
func Uninstall() error                    { return Maintain("uninstall-service", "", "", "", nil) }

type maintenance struct {
	action, sid, core, gui string
	hooks                  Checkpoints
	pkg                    *packageUpdate
}

// Maintain acquires a machine-wide exclusive file handle under the verified
// service directory. It retains the old registration and backups until commit.
func Maintain(action, sid, core, gui string, checkpoints Checkpoints) error {
	return (maintenance{action: action, sid: sid, core: core, gui: gui, hooks: checkpoints}).run()
}

func (m maintenance) run() (result error) {
	if err := validateMaintenance(m.action, m.sid, m.core, m.gui); err != nil {
		return err
	}
	paths, err := ipc.ServicePaths()
	if err != nil {
		return err
	}
	remediate := canRemediateACL(m.action)
	dirs, err := prepareDirectories(remediate, "", "", paths.DataDir, paths.ServiceDir)
	cleanDirs := m.action == "uninstall-service"
	defer func() {
		if (result != nil || cleanDirs) && !errors.Is(result, ipc.ErrServiceOutcomeUnknown) {
			if result == nil && m.pkg != nil && m.action == "uninstall-service" {
				dirs = append(dirs, paths.DataDir, paths.ServiceDir, paths.ClientAuthDir)
			}
			for i := len(dirs) - 1; i >= 0; i-- {
				_ = os.Remove(dirs[i])
			}
		}
	}()
	if err != nil {
		return err
	}
	lock, err := acquireMaintenance(paths.ServiceDir)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(lock)
	return m.locked(paths, &dirs, &cleanDirs)
}

func (m maintenance) locked(paths ipc.InstallPaths, dirs *[]string, cleanDirs *bool) error {
	if err := reconcilePending(paths); err != nil {
		return errors.Join(ipc.ErrServiceOutcomeUnknown, err)
	}
	scm, err := snapshotRegistration(paths.ServiceCorePath)
	if err != nil {
		return err
	}
	defer scm.close()
	if m.action == "refresh-installed-service" && !scm.existed {
		*cleanDirs = true
	} else {
		created, err := prepareDirectories(canRemediateACL(m.action), paths.ClientAuthDir, m.sid, paths.RuleSetsDir, paths.ClientAuthDir)
		*dirs = append(*dirs, created...)
		if err != nil {
			return err
		}
	}
	return m.change(paths, scm)
}

func (m maintenance) change(paths ipc.InstallPaths, scm journalRegistration) (result error) {
	original := scm.original()
	onlyPackage := m.action == "refresh-installed-service" && !original.Exists
	var err error
	if onlyPackage && m.pkg == nil {
		return nil
	}
	if m.action == "refresh-installed-service" && !onlyPackage {
		m.sid, m.gui, err = refreshIdentity(m.core, paths.ServiceMetaPath)
		if err != nil {
			return err
		}
	}
	files, err := m.prepare(paths, onlyPackage)
	if err != nil {
		return err
	}
	defer discardStage(files.dir, &result)
	j, err := prepareJournal(paths, files, m, original, onlyPackage)
	if err != nil {
		return err
	}
	if onlyPackage {
		err = publishPackage(files, j)
	} else {
		err = applyChange(files, scm, j, m.sid, m.action)
	}
	return j.finish(err)
}

func (m maintenance) prepare(paths ipc.InstallPaths, onlyPackage bool) (*serviceFiles, error) {
	if onlyPackage {
		return &serviceFiles{paths: paths, changes: m.pkg.changes}, nil
	}
	installedGUI := ""
	if m.pkg != nil && len(m.pkg.changes) > 0 {
		installedGUI = m.pkg.changes[0].live
	}
	files, err := prepareFiles(paths, m.action == "uninstall-service", canRemediateACL(m.action), m.sid, m.core, m.gui, installedGUI)
	if err != nil || m.pkg == nil {
		return files, err
	}
	if m.action == "uninstall-service" {
		files.changes = append(files.changes, fileChange{live: paths.RuleSetsDir, backup: filepath.Join(files.dir, "old-rulesets")})
	}
	files.changes = append(m.pkg.changes, files.changes...)
	return files, nil
}

func validateMaintenance(action, sid, core, gui string) error {
	switch action {
	case "uninstall-service":
		return nil
	case "refresh-installed-service":
		if !filepath.IsAbs(core) {
			return errors.New("程序路径无效")
		}
		_, err := os.Stat(core)
		return err
	case "repair-service", "install-service":
		if _, err := ipc.ServicePipeSDDL(sid); err != nil {
			return err
		}
		if !filepath.IsAbs(core) || !filepath.IsAbs(gui) {
			return errors.New("程序路径无效")
		}
		if _, err := os.Stat(core); err != nil {
			return err
		}
		_, err := os.Stat(gui)
		return err
	default:
		return errors.New("不支持的服务维护操作")
	}
}

type registration interface {
	stopOriginal() error
	activate(string, string, bool) error
	stopCandidate() error
	restore(bool) error
	remove() error
}

func applyChange(files *serviceFiles, scm registration, hooks Checkpoints, sid, action string) error {
	if hooks != nil {
		if err := hooks.Prepared(); err != nil {
			return err
		}
	}
	if err := scm.stopOriginal(); err != nil {
		return rollbackResult(err, scm.restore(false))
	}
	if err := files.publish(); err != nil {
		return rollbackFiles(err, files, scm, false)
	}
	if action != "uninstall-service" {
		if err := scm.activate(files.paths.ServiceCorePath, sid, action == "refresh-installed-service"); err != nil {
			if errors.Is(err, errRegistrationClaimed) {
				return err
			}
			return rollbackFiles(err, files, scm, true)
		}
	}
	if hooks != nil {
		if err := hooks.Applied(); err != nil {
			return rollbackFiles(err, files, scm, action != "uninstall-service")
		}
	}
	if action == "uninstall-service" {
		if err := scm.remove(); err != nil {
			if errors.Is(err, ipc.ErrServiceOutcomeUnknown) {
				return err
			}
			return rollbackFiles(err, files, scm, false)
		}
	}
	return nil
}

func rollbackFiles(cause error, files *serviceFiles, scm registration, activated bool) error {
	if activated {
		if err := scm.stopCandidate(); err != nil {
			return rollbackResult(cause, err)
		}
	}
	if err := files.restore(); err != nil {
		return rollbackResult(cause, err)
	}
	return rollbackResult(cause, scm.restore(activated))
}

func rollbackResult(cause, restore error) error {
	if restore != nil {
		return errors.Join(cause, ipc.ErrServiceOutcomeUnknown, restore)
	}
	return cause
}

func acquireMaintenance(dir string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(filepath.Join(dir, ".maintenance.lock"))
	if err != nil {
		return 0, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.DELETE, 0, nil, windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_TEMPORARY|windows.FILE_FLAG_DELETE_ON_CLOSE|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return 0, errors.New("另一项服务维护正在进行或无法锁定受保护目录")
	}
	return handle, nil
}

func canRemediateACL(action string) bool {
	return action == "install-service" || action == "repair-service" || action == "uninstall-service"
}

func prepareDirectories(remediate bool, clientDir, clientSID string, dirs ...string) ([]string, error) {
	var created []string
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;GA;;;SY)(A;OICI;GA;;;BA)")
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	for _, dir := range dirs {
		name, err := windows.UTF16PtrFromString(dir)
		if err != nil {
			return created, err
		}
		if err := windows.CreateDirectory(name, &sa); err == nil {
			created = append(created, dir)
		} else if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return created, err
		}
		if err := ensureProtectedDirectory(dir, remediate, clientDir, clientSID); err != nil {
			return created, err
		}
	}
	return created, nil
}

func ensureProtectedDirectory(dir string, remediate bool, clientDir, clientSID string) error {
	if err := ipc.VerifyInstallTree(dir); err == nil || !remediate {
		return err
	}
	if clientDir != "" && dir == clientDir && clientSID != "" {
		if err := ipc.ProtectClientAuthDir(dir, clientSID); err != nil {
			return err
		}
	} else if err := ipc.ProtectDataDir(dir); err != nil {
		return err
	}
	return ipc.VerifyInstallTree(dir)
}

func RefreshIfInstalled(core string) error {
	return Maintain("refresh-installed-service", "", core, "", nil)
}

func refreshIdentity(core, metaPath string) (string, string, error) {
	if err := ipc.VerifyInstallTree(metaPath); err != nil {
		return "", "", err
	}
	meta, err := ipc.ReadServiceMeta(metaPath)
	if err != nil {
		return "", "", err
	}
	gui := filepath.Join(filepath.Dir(core), "Ferry.exe")
	if _, err := os.Stat(gui); os.IsNotExist(err) {
		gui = meta.GUIExePath
	} else if err != nil {
		return "", "", err
	}
	return meta.AuthorizedUserSID, gui, nil
}
