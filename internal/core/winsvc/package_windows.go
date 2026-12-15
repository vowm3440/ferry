//go:build windows

package winsvc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"ferry/internal/instance"
	"ferry/internal/ipc"
	"ferry/internal/wintrust"
	"ferry/internal/xraypin"
	"golang.org/x/sys/windows"
)

type packageUpdate struct {
	installDir, stage string
	changes           []fileChange
	digests           []string
	stageID           diskIdentity
	enlisted          bool
}

// RefreshPackage is invoked from an independently extracted installer payload.
// Backups stay on the destination volume so both images can be renamed back.
func RefreshPackage(core, installDir string) (result error) {
	if !filepath.IsAbs(core) || !filepath.IsAbs(installDir) {
		return errors.New("安装程序路径无效")
	}
	if err := os.MkdirAll(installDir, 0755); err != nil {
		return err
	}
	parent, err := wintrust.PinDirectory(installDir)
	if err != nil {
		return err
	}
	defer parent.Close()
	installDir, err = parent.FinalPath()
	if err != nil {
		return err
	}
	p, err := stagePackage(core, installDir)
	if err != nil {
		return err
	}
	defer func() {
		if !p.enlisted || !errors.Is(result, ipc.ErrServiceOutcomeUnknown) {
			result = errors.Join(result, removePackageStage(p.stage, p.stageID))
		}
	}()
	return (maintenance{action: "refresh-installed-service", core: core, hooks: p, pkg: p}).run()
}

func stagePackage(core, installDir string) (*packageUpdate, error) {
	dir, err := os.MkdirTemp(installDir, ".ferry-package-")
	if err != nil {
		return nil, err
	}
	p := &packageUpdate{installDir: installDir, stage: dir}
	p.stageID, err = identityAt(dir)
	if err != nil {
		return nil, errors.Join(err, os.Remove(dir))
	}
	for _, name := range []string{"Ferry.exe", "ferry-core.exe"} {
		change := fileChange{live: filepath.Join(installDir, name), candidate: filepath.Join(dir, name), backup: filepath.Join(dir, name+".previous")}
		digest, err := copyFileDigest(filepath.Join(filepath.Dir(core), name), change.candidate)
		if err != nil {
			return nil, errors.Join(err, removePackageStage(dir, p.stageID))
		}
		p.changes = append(p.changes, change)
		p.digests = append(p.digests, digest)
	}
	if change, digest, ok, err := stageOptionalPackageOMHY(core, installDir, dir, xraypin.BundledOMHYSHA256); err != nil {
		return nil, errors.Join(err, removePackageStage(dir, p.stageID))
	} else if ok {
		p.changes = append(p.changes, change)
		p.digests = append(p.digests, digest)
	}
	return p, nil
}

func stageOptionalPackageOMHY(core, installDir, stageDir, expectedSHA256 string) (fileChange, string, bool, error) {
	name := xraypin.BundledOMHYFilename
	src := filepath.Join(filepath.Dir(core), name)
	info, err := os.Lstat(src)
	if os.IsNotExist(err) || (err == nil && !info.Mode().IsRegular()) {
		return fileChange{}, "", false, nil
	}
	if err != nil {
		return fileChange{}, "", false, err
	}
	change := fileChange{
		live:      filepath.Join(installDir, name),
		candidate: filepath.Join(stageDir, name),
		backup:    filepath.Join(stageDir, name+".previous"),
	}
	digest, err := copyFileDigest(src, change.candidate)
	if err != nil {
		return fileChange{}, "", false, err
	}
	if subtle.ConstantTimeCompare([]byte(digest), []byte(expectedSHA256)) != 1 {
		_ = os.Remove(change.candidate)
		return fileChange{}, "", false, nil
	}
	return change, digest, true, nil
}

func removePackageStage(dir string, expected diskIdentity) error {
	if dir == "" {
		return nil
	}
	current, err := identityAt(dir)
	if err != nil || !current.Exists {
		return err
	}
	lock, err := wintrust.PinDirectory(dir)
	if err != nil {
		return err
	}
	err = cleanPackagePayload(dir, expected)
	if err = errors.Join(err, lock.Close()); err != nil {
		return err
	}
	return os.Remove(dir)
}

func cleanPackagePayload(dir string, expected diskIdentity) error {
	current, err := identityAt(dir)
	if err != nil || current != expected {
		return errors.New("暂存安装目录已被替换")
	}
	for _, name := range []string{
		"Ferry.exe", "ferry-core.exe", xraypin.BundledOMHYFilename,
		"Ferry.exe.previous", "ferry-core.exe.previous", xraypin.BundledOMHYFilename + ".previous",
	} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func UninstallPackage(core string) error {
	p := &packageUpdate{installDir: filepath.Dir(core)}
	return (maintenance{action: "uninstall-service", hooks: p, pkg: p}).run()
}

func (p *packageUpdate) Prepared() error {
	gui := filepath.Join(p.installDir, "Ferry.exe")
	busy, err := imageBusy(gui)
	if err != nil || !busy {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = instance.ForwardQuit(ctx)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if busy, err := imageBusy(gui); !busy || err != nil {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("请关闭正在使用此安装目录的 Ferry 后重试")
}

func (p *packageUpdate) Applied() error {
	for i, c := range p.changes {
		digest, _, release, err := ipc.HashFileLocked(c.live)
		if err != nil {
			return err
		}
		if err := release(); err != nil {
			return err
		}
		if digest != p.digests[i] {
			return errors.New("安装文件与解包内容不符")
		}
	}
	return nil
}

func imageBusy(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return false, nil
	}
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, windows.CloseHandle(h)
}

func publishPackage(f *serviceFiles, hooks Checkpoints) error {
	if err := hooks.Prepared(); err != nil {
		return err
	}
	if err := f.publish(); err != nil {
		return rollbackResult(err, f.restore())
	}
	if err := hooks.Applied(); err != nil {
		return rollbackResult(err, f.restore())
	}
	return nil
}

func discardStage(dir string, result *error) {
	if dir == "" || errors.Is(*result, ipc.ErrServiceOutcomeUnknown) {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		*result = errors.Join(*result, err, fmt.Errorf("无法清理暂存目录 %s", dir))
	}
}
