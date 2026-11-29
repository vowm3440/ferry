package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"ferry/internal/store"
)

type BackupInfo struct {
	Format string `json:"format"` // "dpapi" | "portable"
}

// InspectBackup detects whether a backup file is DPAPI or portable password-encrypted.
func (s *System) InspectBackup(ctx context.Context, path string) (BackupInfo, error) {
	if ctx.Err() != nil {
		return BackupInfo{}, errors.New("检查备份已取消")
	}
	raw, err := readBoundedBackup(path)
	if err != nil {
		return BackupInfo{}, err
	}
	format := store.DetectBackupFormat(raw)
	if format == "" {
		return BackupInfo{}, store.ErrInvalidBackupFormat
	}
	return BackupInfo{Format: format}, nil
}

// ExportPortableBackup exports full application state encrypted with Argon2id + AES-256-GCM.
func (s *System) ExportPortableBackup(ctx context.Context, path, passphrase string) error {
	if ctx.Err() != nil {
		return errors.New("备份已取消")
	}
	if !filepath.IsAbs(path) {
		return errors.New("备份路径须为绝对路径")
	}
	s.session.mu.Lock()
	data, err := json.Marshal(s.session.snapshot())
	s.session.mu.Unlock()
	if err != nil {
		return errors.New("备份无法编码")
	}
	sealed, err := store.SealPortable(data, passphrase)
	if err != nil {
		return err
	}
	return writeExclusiveBackup(ctx, path, sealed)
}

// RestorePortableBackup auto-detects DPAPI vs portable format, validates before commit,
// and saves a pre-restore local DPAPI snapshot before atomically applying.
func (s *System) RestorePortableBackup(ctx context.Context, path, passphrase string) error {
	if ctx.Err() != nil {
		return errors.New("恢复已取消")
	}
	raw, err := readBoundedBackup(path)
	if err != nil {
		return err
	}
	plain, err := decryptBackupBytes(path, raw, passphrase)
	if err != nil {
		return err
	}
	next, err := decodeSession(plain)
	if err != nil {
		return errors.New("备份配置未通过校验：" + err.Error())
	}
	if err = validateImportedConfig(next.Config); err != nil {
		return errors.New("备份配置未通过校验：超过内核支持范围")
	}
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	s.session.savePreRestoreSnapshot()
	return s.session.reconfigure(ctx, next)
}

func decryptBackupBytes(path string, raw []byte, passphrase string) ([]byte, error) {
	switch store.DetectBackupFormat(raw) {
	case "dpapi":
		data, err := store.New(path).Load()
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			return nil, errors.New("备份为空或不存在")
		}
		return data, nil
	case "portable":
		return store.OpenPortable(raw, passphrase)
	default:
		return nil, store.ErrInvalidBackupFormat
	}
}

func readBoundedBackup(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("备份路径须为绝对路径")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("无法读取备份文件")
	}
	defer file.Close()
	limit := int64(store.MaxBytes + (2 << 20))
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit || len(raw) == 0 {
		return nil, store.ErrInvalidBackupFormat
	}
	return raw, nil
}

func writeExclusiveBackup(ctx context.Context, path string, payload []byte) error {
	staging, err := os.MkdirTemp(filepath.Dir(path), ".ferry-backup-")
	if err != nil {
		return errors.New("无法创建备份临时目录")
	}
	defer os.Remove(staging)
	temporary := filepath.Join(staging, "backup.dat")
	defer os.Remove(temporary)
	if err := os.WriteFile(temporary, payload, 0600); err != nil {
		return errors.New("无法写入备份文件")
	}
	if ctx.Err() != nil {
		return errors.New("备份已取消")
	}
	if err := os.Link(temporary, path); err != nil {
		return errors.New("无法创建备份，请选择同一磁盘上尚不存在的文件")
	}
	return nil
}

func (s *Session) savePreRestoreSnapshot() {
	if s.storage == nil || s.configDir == "" {
		return
	}
	data, err := json.Marshal(s.snapshot())
	if err != nil || len(data) == 0 {
		return
	}
	_ = store.New(filepath.Join(s.configDir, "state.pre-restore.dat")).Save(data)
}
