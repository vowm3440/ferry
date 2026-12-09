// Package wintrust reads and authenticates local files. On Windows it locks
// their directory chain and opens the file without write or delete sharing.
package wintrust

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"sync"
)

var (
	ErrTrust       = errors.New("发行签名系统信任验证失败")
	ErrUnsafeFile  = errors.New("发行文件类型不安全")
	ErrFileAccess  = errors.New("无法锁定或读取发行文件身份")
	ErrCleanup     = errors.New("发行签名验证资源释放失败")
	ErrUnsupported = errors.New("发行签名验证仅支持 Windows")
)

// FileIdentity is a volume serial number and file index captured from the
// locked handle. It is an identity snapshot, not an authorization decision.
type FileIdentity struct {
	VolumeSerialNumber uint32
	Index              uint64
}

// VerifiedFile retains the file lock until Close. Its identity getters return
// values, and never expose the handle or Windows-owned certificate memory.
type VerifiedFile struct {
	finalPath  string
	identity   FileIdentity
	signerSPKI string
	release    *fileRelease
	reader     io.ReaderAt
	size       int64
	verify     func([]spkiPin) (string, error)
}

type fileRelease struct {
	once  sync.Once
	close func() error
	err   error
}

// Verify requires trusted, compile-time publisher pins from its caller. Pins
// are exactly 64 hexadecimal characters; no prefix or whitespace is accepted.
// Missing or malformed pins are rejected before any OS or filesystem access.
// Application callers must never source pins from environment, IPC or config.
func Verify(path string, pins []string) (*VerifiedFile, error) {
	allowed, err := parsePins(pins)
	if err != nil {
		return nil, err
	}
	return verifyNative(path, allowed)
}

// CopyTo reads the complete file from the retained handle, including the last
// byte. The caller's limit is checked before and during the read.
func (file *VerifiedFile) CopyTo(dst io.Writer, limit int64) (int64, error) {
	if file.size < 0 || file.size > limit || limit < 1 || limit == math.MaxInt64 {
		return 0, ErrUnsafeFile
	}
	n, err := io.Copy(dst, io.NewSectionReader(file.reader, 0, limit+1))
	if err != nil || n != file.size || n > limit {
		return 0, ErrFileAccess
	}
	return n, nil
}

func (file *VerifiedFile) Digest(limit int64) (string, int64, error) {
	hash := sha256.New()
	n, err := file.CopyTo(hash, limit)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), n, nil
}

// VerifySigner checks publisher trust on the same handle used by Digest.
func (file *VerifiedFile) VerifySigner(pins []string) (string, error) {
	allowed, err := parsePins(pins)
	if err != nil {
		return "", err
	}
	if file.verify == nil {
		return "", ErrUnsupported
	}
	return file.verify(allowed)
}

// FinalPath is the normalized final DOS path of the locked file handle.
func (file *VerifiedFile) FinalPath() string { return file.finalPath }

// FileID returns the locked file's identity by value.
func (file *VerifiedFile) FileID() FileIdentity { return file.identity }

// SignerSPKI is the signer's SPKI SHA-256 digest in lowercase hexadecimal.
func (file *VerifiedFile) SignerSPKI() string { return file.signerSPKI }

// Close releases the file lock. It is safe to call more than once. The identity
// snapshots remain readable, but must no longer authorize use of the path.
func (file *VerifiedFile) Close() error {
	if file == nil || file.release == nil {
		return nil
	}
	file.release.once.Do(func() { file.release.err = file.release.close() })
	return file.release.err
}
