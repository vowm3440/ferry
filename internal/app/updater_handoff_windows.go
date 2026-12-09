//go:build windows

package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"ferry/internal/update"
	"ferry/internal/wintrust"
	"golang.org/x/sys/windows"
)

// Copy the running GUI image into private staging. Its distinct name also
// keeps the installer's Ferry.exe shutdown/replace sequence independent.
func copyGuardImage(dir string) (*wintrust.VerifiedFile, error) {
	source, err := os.Executable()
	if err != nil {
		return nil, err
	}
	image, err := wintrust.Open(source)
	if err != nil {
		return nil, err
	}
	defer image.Close()
	path := filepath.Join(dir, guardPrefix+rand.Text()+".exe")
	dest, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	digest := sha256.New()
	n, copyErr := image.CopyTo(io.MultiWriter(dest, digest), update.MaxDownloadBytes)
	if err := errors.Join(copyErr, dest.Close()); err != nil {
		os.Remove(path)
		return nil, err
	}
	copy, err := wintrust.Open(path)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	got, size, err := copy.Digest(update.MaxDownloadBytes)
	if err != nil || size != n || got != hex.EncodeToString(digest.Sum(nil)) {
		copy.Close()
		os.Remove(path)
		return nil, errGuard
	}
	return copy, nil
}

type guardChild struct {
	request io.Writer
	reply   io.Reader
	abort   func()
	reap    func()
}

const (
	guardVerifyTimeout = 2 * time.Minute // Allow a full second hash of a 512 MiB release.
	guardLaunchTimeout = 30 * time.Second
	guardCleanupGrace  = time.Second
)

func startGuard(copy *wintrust.VerifiedFile) (*guardChild, error) {
	path := copy.FinalPath()
	cmd := exec.Command(path, guardMode)
	cmd.Dir = filepath.Dir(path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	request, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	reply, err := cmd.StdoutPipe()
	if err != nil {
		request.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		request.Close()
		reply.Close()
		return nil, err
	}
	return &guardChild{
		request: request, reply: reply,
		abort: func() { _ = cmd.Process.Kill() },
		reap: func() {
			_ = request.Close()
			_ = reply.Close()
			_ = cmd.Wait()
			_ = os.Remove(path)
		},
	}, nil
}

func launchGuardedInstaller(ctx context.Context, file *wintrust.VerifiedFile, m update.Manifest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	copy, err := copyGuardImage(filepath.Dir(file.FinalPath()))
	if err != nil {
		return err
	}
	path := copy.FinalPath()
	child, err := startGuard(copy)
	copy.Close()
	if err != nil {
		os.Remove(path)
		return err
	}
	raw, sig := m.SignedDocument()
	return child.handoff(ctx, guardRequest{raw, sig, m.Channel(), file.FileID()})
}

func (child *guardChild) awaitReady(ctx context.Context, req guardRequest) error {
	ready := make(chan error, 1)
	go func() {
		err := json.NewEncoder(child.request).Encode(req)
		if err == nil {
			err = readGuardByte(child.reply, 'R')
		}
		ready <- err
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-ready:
		if err != nil {
			return err
		}
		return ctx.Err()
	}
}

func (child *guardChild) handoff(ctx context.Context, req guardRequest) error {
	verifyCtx, stopVerify := context.WithTimeout(ctx, guardVerifyTimeout)
	err := child.awaitReady(verifyCtx, req)
	stopVerify()
	if err != nil {
		// No G was sent. This guard cannot launch an installer.
		reaped := make(chan struct{})
		go func() {
			child.abort()
			child.reap()
			close(reaped)
		}()
		select {
		case <-reaped:
		case <-time.After(guardCleanupGrace):
		}
		return err
	}

	// Only the guard may resolve an authorized launch. Keep its pipes open
	// after the caller's deadline so a late ACK or UAC refusal reaches the GUI.
	launchCtx, stopLaunch := context.WithTimeout(ctx, guardLaunchTimeout)
	defer stopLaunch()
	decision := make(chan error, 1)
	go func() {
		_, err := child.request.Write([]byte{'G'})
		if err == nil {
			err = readGuardByte(child.reply, 'L')
		}
		if err == nil {
			decision <- nil
		}
		child.reap()
		if err != nil {
			// After a broken pipe, allow retry once the guard has actually exited.
			decision <- err
		}
	}()
	select {
	case err := <-decision:
		return err
	case <-launchCtx.Done():
		return &pendingUpdateLaunch{decision}
	}
}
