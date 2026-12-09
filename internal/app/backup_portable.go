package app

import (
	"bufio"
	"bytes"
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
	var plain []byte
	if bytes.HasPrefix(raw, []byte(store.DPAPIHeader)) {
		plain, err = store.OpenDPAPI(raw)
	} else {
		plain, err = store.OpenPortable(raw, passphrase)
	}
	if err != nil {
		return err
	}
	return s.restoreBackupPayload(ctx, plain)
}

func (s *System) restoreBackupPayload(ctx context.Context, plain []byte) error {
	next, err := decodeSession(plain)
	if err != nil {
		return errors.New("备份配置未通过校验：" + err.Error())
	}
	if err = validateImportedConfig(next.Config); err != nil {
		return errors.New("备份配置未通过校验：超过内核支持范围")
	}
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	if ctx.Err() != nil {
		return errors.New("恢复已取消")
	}
	if err := s.session.savePreRestoreSnapshot(); err != nil {
		return err
	}
	// The local profile's migration receipt belongs to this installation. Restoring a backup
	// explicitly selects its preferences, even when they happen to be the defaults.
	next.BootPreferences = bootPreferenceState{LegacyRead: s.session.bootPrefs.LegacyRead, ThemeChosen: true, LanguageChosen: true}
	return s.session.reconfigure(ctx, next)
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
	reader := bufio.NewReader(file)
	prefix, _ := reader.Peek(len(store.DPAPIHeader))
	limit := int64(store.MaxPortableBytes)
	if string(prefix) == store.DPAPIHeader {
		limit = store.MaxDPAPIBytes
	}
	raw, err := io.ReadAll(io.LimitReader(reader, limit+1))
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

func (s *Session) savePreRestoreSnapshot() error {
	if s.storage == nil {
		return nil
	}
	data, err := s.storage.Load()
	if err != nil {
		return errors.New("无法读取原配置以保存恢复前快照")
	}
	if len(data) == 0 {
		if s.hadStoredState {
			return errors.New("原配置已丢失，无法保存恢复前快照")
		}
		return nil
	}
	dir := s.configDir
	if file, ok := s.storage.(interface{ Path() string }); ok && (dir == "" || dir == ".") {
		dir = filepath.Dir(file.Path())
	}
	if !filepath.IsAbs(dir) {
		return errors.New("无法确定恢复前快照的保存目录")
	}
	if err := store.New(filepath.Join(dir, "state.pre-restore.dat")).Save(data); err != nil {
		return errors.Join(errors.New("恢复前快照保存失败"), err)
	}
	return nil
}
