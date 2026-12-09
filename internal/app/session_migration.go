package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"ferry/internal/store"
)

const sessionVersion = 2

// Preserve the old, still-readable schema before its first durable overwrite.
// A failed primary Save may retry without overwriting an earlier rollback point.
func (s *Session) preserveLegacyFile() error {
	if s.legacyDigest == nil {
		return nil
	}
	data, err := s.storage.Load()
	if err != nil || len(data) == 0 {
		return errors.New("无法读取待升级的原配置，未写入新版状态")
	}
	if sha256.Sum256(data) != *s.legacyDigest {
		return errors.New("待升级的原配置已变化，请重新加载")
	}
	dir := s.configDir
	if file, ok := s.storage.(interface{ Path() string }); ok {
		dir = filepath.Dir(file.Path())
	}
	if !filepath.IsAbs(dir) {
		return errors.New("升级旧状态前须指定备份目录")
	}
	return archiveLegacySession(dir, data)
}

func archiveLegacySession(dir string, data []byte) error {
	main := filepath.Join(dir, "state.pre-v2.dat")
	match, err := sameArchive(main, data)
	if err != nil {
		return err
	}
	if match {
		return nil
	}
	stage, err := os.MkdirTemp(dir, ".ferry-v1-")
	if err != nil {
		return errors.New("无法暂存升级前备份")
	}
	defer os.Remove(stage)
	src := filepath.Join(stage, "v1.dat")
	defer os.Remove(src)
	if err = store.New(src).Save(data); err != nil {
		return err
	}
	if err = os.Link(src, main); err == nil {
		return nil
	}
	if !errors.Is(err, os.ErrExist) {
		return errors.New("无法创建升级前备份，原配置未覆盖")
	}
	if match, err = sameArchive(main, data); err != nil || match {
		return err
	}
	other := filepath.Join(dir, fmt.Sprintf("state.pre-v2-%x.dat", sha256.Sum256(data)))
	if err = os.Link(src, other); err == nil {
		return nil
	}
	if errors.Is(err, os.ErrExist) {
		if match, err = sameArchive(other, data); err == nil && match {
			return nil
		}
	}
	return errors.New("无法保留该版本的升级前备份，原配置未覆盖")
}

func sameArchive(path string, data []byte) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return false, errors.New("升级前备份路径无效或不可读")
	}
	prev, err := store.New(path).Load()
	if err != nil {
		return false, err
	}
	return bytes.Equal(prev, data), nil
}
