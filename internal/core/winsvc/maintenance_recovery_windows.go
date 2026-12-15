//go:build windows

package winsvc

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"ferry/internal/ipc"
	"ferry/internal/wintrust"
	"ferry/internal/xraypin"
)

func reconcilePending(paths ipc.InstallPaths) error {
	path := filepath.Join(paths.ServiceDir, journalName)
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := ipc.VerifyInstallTree(path); err != nil {
		return err
	}
	j, err := readJournal(path, paths)
	if err != nil {
		return err
	}
	if j.Phase == journalSettled {
		return j.cleanup()
	}
	if j.Phase == journalPrepared {
		return j.finish(nil)
	}
	scm, err := snapshotRegistration(paths.ServiceCorePath)
	if err != nil {
		return err
	}
	defer scm.close()
	if err := j.recover(paths.ClientAuthDir, scm); err != nil {
		return err
	}
	return j.finish(nil)
}

func readJournal(path string, p ipc.InstallPaths) (*journal, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	j := &journal{path: path, written: true, protect: ipc.ProtectAdminFile}
	if err := json.Unmarshal(data, &j.maintenanceRecord); err != nil || !j.valid(p) {
		return nil, errors.New("服务维护恢复记录无效，原备份已保留")
	}
	return j, nil
}

func (j *journal) valid(p ipc.InstallPaths) bool {
	if j.Version != 1 || j.Phase < journalPrepared || j.Phase > journalSettled || len(j.Files) < 1 || len(j.Files) > 10 {
		return false
	}
	if j.Phase == journalDeleting && !j.Remove || j.OnlyPackage != (j.Stage == "") ||
		j.OnlyPackage && (j.Registration.Exists || j.Remove || j.PackageStage == "") || (j.PackageStage != "") != j.PackageID.Exists {
		return false
	}
	if j.Stage != "" && (filepath.Dir(j.Stage) != p.ServiceDir || !strings.HasPrefix(filepath.Base(j.Stage), ".maintenance-")) {
		return false
	}
	if j.PackageStage != "" && (!filepath.IsAbs(j.PackageStage) || !strings.HasPrefix(filepath.Base(j.PackageStage), ".ferry-package-")) {
		return false
	}
	allowed := map[string]string{
		p.ServiceCorePath: "old-core", p.ServiceMetaPath: "old-meta", p.ClientAuthPath: "old-auth",
		serviceOMHYPath(p): "old-omhy", filepath.Join(p.DataDir, "cache.db"): "old-cache", p.RuleSetsDir: "old-rulesets",
	}
	seen := map[string]bool{}
	for _, file := range j.Files {
		if seen[file.Live] {
			return false
		}
		seen[file.Live] = true
		if name, ok := allowed[file.Live]; ok && j.Stage != "" && file.Backup == filepath.Join(j.Stage, name) {
			continue
		}
		name := filepath.Base(file.Live)
		if j.PackageStage == "" || !isPackageBinary(name) || filepath.Dir(file.Live) != filepath.Dir(j.PackageStage) ||
			file.Backup != filepath.Join(j.PackageStage, name+".previous") {
			return false
		}
	}
	if j.PackageStage != "" && (!seen[filepath.Join(filepath.Dir(j.PackageStage), "Ferry.exe")] ||
		!seen[filepath.Join(filepath.Dir(j.PackageStage), "ferry-core.exe")]) {
		return false
	}
	return j.OnlyPackage || seen[p.ServiceCorePath] && seen[p.ServiceMetaPath] && seen[p.ClientAuthPath]
}

func isPackageBinary(name string) bool {
	return name == "Ferry.exe" || name == "ferry-core.exe" || name == xraypin.BundledOMHYFilename
}

func (j *journal) recover(clientDir string, scm journalRegistration) error {
	live := scm.original()
	if j.Phase == journalDeleting && !live.Exists {
		return nil
	}
	if (j.OnlyPackage || j.Phase == journalConflict) && live.Exists {
		return errors.New("安装恢复期间检测到其他服务注册项")
	}
	if j.PackageStage != "" {
		lock, err := wintrust.PinDirectory(j.PackageStage)
		if err != nil {
			return err
		}
		defer lock.Close()
		id, err := identityAt(j.PackageStage)
		if err != nil || id != j.PackageID {
			return errors.New("暂存安装目录身份已改变")
		}
	}
	files := &serviceFiles{}
	changed := false
	for _, file := range j.Files {
		c, err := file.restorable()
		if err != nil {
			return err
		}
		changed = changed || c.saved || c.installed
		files.changes = append(files.changes, c)
	}
	if j.ClientDACL != "" {
		files.accessChanged = true
		files.restoreAccess = func() error { return setDirectoryDACL(clientDir, j.ClientDACL) }
	}
	if j.OnlyPackage || !changed && j.Registration == live {
		return files.restore()
	}
	if err := scm.rewind(j.Registration); err != nil {
		return err
	}
	if err := scm.stopCandidate(); err != nil {
		return err
	}
	if err := files.restore(); err != nil {
		return err
	}
	return scm.restore(true)
}

func (f recordedFile) restorable() (fileChange, error) {
	c := fileChange{live: f.Live, backup: f.Backup}
	live, err := identityAt(f.Live)
	if err != nil {
		return c, err
	}
	saved, err := identityAt(f.Backup)
	if err != nil {
		return c, err
	}
	switch {
	case !saved.Exists && live == f.Old:
		return c, nil
	case saved.Exists && saved == f.Old && (!live.Exists || live == f.Next):
		c.saved = true
	case !f.Old.Exists && !saved.Exists && f.Next.Exists && live == f.Next:
		c.installed = true
	default:
		return c, errors.New("恢复文件与原维护记录不符，已保留备份")
	}
	return c, nil
}
