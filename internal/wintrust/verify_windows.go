//go:build windows

package wintrust

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Open locks every path component before exposing the regular file for use.
func Open(path string) (*VerifiedFile, error) {
	return wrapLockedFile(openLockedFileWith(path, true))
}

// OpenFile locks the regular file handle itself and verifies its kernel-resolved
// canonical path without opening ancestor directories. This allows unprivileged
// clients to verify read-only files stored inside admin-only ProgramData trees.
func OpenFile(path string) (*VerifiedFile, error) {
	return wrapLockedFile(openLockedFileWith(path, false))
}

func wrapLockedFile(file *lockedFile, err error) (*VerifiedFile, error) {
	if err != nil {
		return nil, err
	}
	return &VerifiedFile{finalPath: file.finalPath, identity: file.identity,
		reader: file.reader, size: file.size, verify: file.verifySigner,
		release: &fileRelease{close: file.close}}, nil
}

func (file *lockedFile) verifySigner(pins []spkiPin) (string, error) {
	conn, err := file.reader.SyscallConn()
	if err != nil {
		return "", ErrFileAccess
	}
	var pin string
	var trustErr error
	err = conn.Control(func(fd uintptr) {
		var der []byte
		der, trustErr = verifiedSignerCertificate(file.finalPath, windows.Handle(fd))
		if trustErr == nil {
			pin, trustErr = validateSignerDER(der, pins)
		}
	})
	return pin, errors.Join(err, trustErr)
}

func verifyNative(path string, pins []spkiPin) (*VerifiedFile, error) {
	file, err := Open(path)
	if err != nil {
		return nil, err
	}
	file.signerSPKI, err = file.verify(pins)
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func joinCleanup(original, cleanup error) error { return errors.Join(original, cleanup) }
