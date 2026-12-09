//go:build windows

package winsvc

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"ferry/internal/ipc"
	"golang.org/x/sys/windows"
)

// The protected journal is published before the first stop/rename. The lock
// serializes recovery with normal maintenance. A new helper can distinguish
// an abandoned rename, a confirmed deletion, and an unrelated replacement.
const journalName = ".maintenance.json"

type maintenanceRecord struct {
	Version, Phase                  int
	OnlyPackage, Remove             bool
	Stage, PackageStage, ClientDACL string
	Registration                    registrationImage
	Files                           []recordedFile
	PackageID                       diskIdentity
}

const (
	journalPrepared = iota
	journalApplying
	journalDeleting
	journalConflict
	journalSettled
)

type journal struct {
	maintenanceRecord
	path    string
	hooks   Checkpoints
	protect func(string) error
	pkg     *packageUpdate
	written bool
}

type recordedFile struct {
	Live, Backup, Candidate string
	Old, Next               diskIdentity
}

type diskIdentity struct {
	Volume uint32
	Index  uint64
	Exists bool
}

func prepareJournal(paths ipc.InstallPaths, files *serviceFiles, m maintenance, reg registrationImage, onlyPackage bool) (*journal, error) {
	j := &journal{path: filepath.Join(paths.ServiceDir, journalName), hooks: m.hooks, pkg: m.pkg, protect: ipc.ProtectAdminFile}
	j.Version, j.Stage, j.OnlyPackage, j.Remove = 1, files.dir, onlyPackage, m.action == "uninstall-service"
	j.Registration, j.ClientDACL = reg, files.originalAccess
	if m.pkg != nil {
		j.PackageStage = m.pkg.stage
		id, err := identityAt(m.pkg.stage)
		if err != nil {
			return nil, err
		}
		if m.pkg.stageID.Exists && id != m.pkg.stageID {
			return nil, errors.New("暂存安装目录身份已改变")
		}
		j.PackageID = id
	}
	for _, c := range files.changes {
		old, err := identityAt(c.live)
		if err != nil {
			return nil, err
		}
		next, err := identityAt(c.candidate)
		if err != nil {
			return nil, err
		}
		if c.candidate != "" && !next.Exists {
			return nil, errors.New("服务维护候选文件缺失")
		}
		j.Files = append(j.Files, recordedFile{Live: c.live, Backup: c.backup, Candidate: c.candidate, Old: old, Next: next})
	}
	return j, nil
}

func identityAt(path string) (diskIdentity, error) {
	if path == "" {
		return diskIdentity{}, nil
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return diskIdentity{}, err
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
		return diskIdentity{}, nil
	}
	if err != nil {
		return diskIdentity{}, err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return diskIdentity{}, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileIndexHigh == 0 && info.FileIndexLow == 0 {
		return diskIdentity{}, errors.New("无法核实维护文件身份")
	}
	return diskIdentity{info.VolumeSerialNumber, uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow), true}, nil
}

func (j *journal) Prepared() error {
	if err := j.write(journalPrepared); err != nil {
		return err
	}
	j.written = true
	if j.pkg != nil {
		j.pkg.enlisted = true
	}
	if j.hooks != nil {
		if err := j.hooks.Prepared(); err != nil {
			return err
		}
	}
	// Consent and graceful GUI shutdown can take time. Confirm the snapshot
	// still describes the files about to be moved.
	for _, f := range j.Files {
		old, oldErr := identityAt(f.Live)
		next, nextErr := identityAt(f.Candidate)
		if oldErr != nil || nextErr != nil || old != f.Old || next != f.Next {
			return errors.New("服务维护准备期间文件已改变")
		}
	}
	return j.write(journalApplying)
}

func (j *journal) Applied() error {
	if j.hooks != nil {
		if err := j.hooks.Applied(); err != nil {
			return err
		}
	}
	if j.Remove {
		// DeleteService is irreversible once Windows accepts it.
		return j.write(journalDeleting)
	}
	return nil
}

func (j *journal) write(phase int) error {
	j.Phase = phase
	data, err := json.Marshal(j.maintenanceRecord)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(j.path), ".journal-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := j.protect(tmp.Name()); err != nil {
		return err
	}
	from, err := windows.UTF16PtrFromString(tmp.Name())
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(j.path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

func (j *journal) finish(cause error) error {
	if j.written && errors.Is(cause, errRegistrationClaimed) {
		return errors.Join(cause, j.write(journalConflict))
	}
	if !j.written || errors.Is(cause, ipc.ErrServiceOutcomeUnknown) && !errors.Is(cause, errOriginalChanged) {
		return cause
	}
	if err := j.write(journalSettled); err != nil {
		return errors.Join(cause, ipc.ErrServiceOutcomeUnknown, err)
	}
	if err := j.cleanup(); err != nil {
		return errors.Join(cause, ipc.ErrServiceOutcomeUnknown, err)
	}
	return cause
}

func (j *journal) cleanup() error {
	if j.Stage != "" {
		if err := os.RemoveAll(j.Stage); err != nil {
			return fmt.Errorf("无法清理已结束的维护目录 %s: %w", j.Stage, err)
		}
	}
	if err := removePackageStage(j.PackageStage, j.PackageID); err != nil {
		return err
	}
	return os.Remove(j.path)
}
