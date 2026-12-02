// Package xraypin provides zero-execution path validation and constant-time
// SHA-256 pinning for the optional local xray-core auxiliary binary.
package xraypin

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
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
	info, err := os.Lstat(cleaned)
	if err != nil {
		if os.IsNotExist(err) {
			return BinaryInfo{Exists: false, Path: cleaned}, errors.New("找不到指定的 xray 可执行文件")
		}
		return BinaryInfo{}, errors.New("无法读取 xray 文件信息")
	}
	if !info.Mode().IsRegular() {
		return BinaryInfo{}, errors.New("Xray 辅核必须是本机常规文件，禁止符号链接或目录")
	}
	if info.Size() <= 0 || info.Size() > maxBinaryBytes {
		return BinaryInfo{}, errors.New("Xray 辅核文件大小异常")
	}
	digest, err := hashFileSHA256(cleaned)
	if err != nil {
		return BinaryInfo{}, err
	}
	return BinaryInfo{Exists: true, Path: cleaned, Size: info.Size(), SHA256: digest}, nil
}

// VerifyBinary validates the path and enforces constant-time SHA-256 equality.
func VerifyBinary(rawPath, expectedSHA256 string) (string, error) {
	expected := strings.ToLower(strings.TrimSpace(expectedSHA256))
	if len(expected) != 64 {
		return "", errors.New("Xray 辅核未锁定有效的 64 位 SHA-256 哈希")
	}
	if _, err := hex.DecodeString(expected); err != nil {
		return "", errors.New("Xray 辅核 SHA-256 哈希格式无效")
	}
	info, err := InspectBinary(rawPath)
	if err != nil {
		return "", err
	}
	if subtle.ConstantTimeCompare([]byte(info.SHA256), []byte(expected)) != 1 {
		return "", errors.New("Xray 辅核 SHA-256 校验失败（文件可能已被篡改或更新，请重新核对锁定）")
	}
	return info.Path, nil
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("无法打开 Xray 可执行文件以计算 SHA-256")
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxBinaryBytes+1)); err != nil {
		return "", errors.New("计算 Xray SHA-256 校验和失败")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
