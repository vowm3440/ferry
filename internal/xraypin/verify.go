// Package xraypin provides zero-execution path validation and constant-time
// SHA-256 pinning for the optional local xray-core auxiliary binary.
package xraypin

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"ferry/internal/wintrust"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

const maxBinaryBytes = 256 << 20 // 256 MiB hard safety cap.

// BinaryInfo describes a validated local xray binary without executing it.
type BinaryInfo struct {
	Exists bool   `json:"exists"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// ValidatePath checks that rawPath points to a safe, local, regular executable.
func ValidatePath(rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || len(trimmed) > 1024 || strings.ContainsFunc(trimmed, unicode.IsControl) {
		return "", errors.New("Xray 可执行文件路径无效")
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return "", errors.New("禁止使用网络共享路径（UNC）作为 Xray 辅核")
	}
	cleaned := filepath.Clean(trimmed)
	if !filepath.IsAbs(cleaned) {
		return "", errors.New("Xray 辅核路径必须为本机绝对路径")
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(cleaned), ".exe") {
		return "", errors.New("Windows 下 Xray 辅核必须为 .exe 可执行文件")
	}
	return cleaned, nil
}

// InspectBinary reads the binary bytes and computes its SHA-256 without executing it.
func InspectBinary(rawPath string) (BinaryInfo, error) {
	cleaned, err := ValidatePath(rawPath)
	if err != nil {
		return BinaryInfo{}, err
	}
	file, err := wintrust.Open(cleaned)
	if err != nil {
		if _, statErr := os.Lstat(cleaned); os.IsNotExist(statErr) {
			return BinaryInfo{Path: cleaned}, errors.New("找不到指定的 xray 可执行文件")
		}
		return BinaryInfo{}, err
	}
	defer file.Close()
	hash, size, err := file.Digest(maxBinaryBytes)
	if err != nil || size == 0 {
		return BinaryInfo{}, errors.New("Xray 辅核文件大小或内容异常")
	}
	return BinaryInfo{Exists: true, Path: file.FinalPath(), Size: size, SHA256: hash}, nil
}

// LockBinary holds the authenticated executable and its path stable through Start.
func LockBinary(rawPath, expectedSHA256 string) (*wintrust.VerifiedFile, error) {
	return lockBinaryWith(rawPath, expectedSHA256, wintrust.Open)
}

func lockBinaryWith(rawPath, expectedSHA256 string, open func(string) (*wintrust.VerifiedFile, error)) (*wintrust.VerifiedFile, error) {
	expected := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if len(expected) != 64 {
		return nil, errors.New("Xray 辅核未锁定有效的 64 位 SHA-256 哈希")
	}
	if _, err := hex.DecodeString(expected); err != nil {
		return nil, errors.New("Xray 辅核 SHA-256 哈希格式无效")
	}
	path, err := ValidatePath(rawPath)
	if err != nil {
		return nil, err
	}
	file, err := open(path)
	if err != nil {
		return nil, err
	}
	hash, size, err := file.Digest(maxBinaryBytes)
	if err != nil || size == 0 || subtle.ConstantTimeCompare([]byte(hash), []byte(expected)) != 1 {
		file.Close()
		return nil, errors.New("Xray 辅核 SHA-256 校验失败（文件可能已被篡改或更新，请重新核对锁定）")
	}
	return file, nil
}

func VerifyBinary(rawPath, expectedSHA256 string) (string, error) {
	file, err := LockBinary(rawPath, expectedSHA256)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return file.FinalPath(), nil
}

// VerifyBinaryFile verifies a regular file's constant-time SHA-256 without
// opening ancestor directories, for read-only inspection inside admin-only dirs.
func VerifyBinaryFile(rawPath, expectedSHA256 string) (string, error) {
	file, err := lockBinaryWith(rawPath, expectedSHA256, wintrust.OpenFile)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return file.FinalPath(), nil
}
