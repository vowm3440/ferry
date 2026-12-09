//go:build windows

package app

import (
	"bufio"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"ferry/internal/release"
	"ferry/internal/update"
	"ferry/internal/wintrust"
	"golang.org/x/sys/windows"
)

const guardMode = "--internal-update-guard"
const guardPrefix = ".ferry-guard-"

var errGuard = errors.New("无法验证更新安装程序或确认启动")

type guardRequest struct {
	Document, Signature []byte
	Channel             string
	FileID              wintrust.FileIdentity
}

// RunUpdateGuardMode runs before GUI initialization and the single-instance
// lock. The protocol carries a signed manifest and file identity, never an
// executable path or arguments to run.
func RunUpdateGuardMode(args []string) bool {
	if len(args) == 0 || args[0] != guardMode {
		return false
	}
	if len(args) == 1 {
		if feed, err := release.RequireUpdateFeed(); err == nil {
			_ = runUpdateGuard(feed.PublicKey)
		}
	}
	return true
}

func runUpdateGuard(key ed25519.PublicKey) error {
	path, err := os.Executable()
	if err != nil || !isGuardName(filepath.Base(path)) || !hasParentPipes() {
		return errGuard
	}
	dir, err := wintrust.PrivateStageDirectory(filepath.Dir(path), false)
	if err != nil {
		return err
	}
	defer dir.Close()
	file, err := openGuardedArtifact(filepath.Dir(path), key)
	if err != nil {
		return err
	}
	defer file.Close()
	return guardLaunch(file.FinalPath(), os.Stdin, os.Stdout, launchInstallerExecutable)
}

func guardLaunch(path string, request io.Reader, reply io.Writer, launch func(string) (windows.Handle, error)) error {
	if _, err := reply.Write([]byte{'R'}); err != nil {
		return err
	}
	if err := readGuardByte(request, 'G'); err != nil {
		return err
	}
	process, err := launch(path)
	if err != nil {
		return err
	}
	if process == 0 || process == windows.InvalidHandle {
		return errGuard
	}
	defer windows.CloseHandle(process)
	state, err := windows.WaitForSingleObject(process, 0)
	if err != nil {
		return err
	}
	// Even if the GUI disappears before reading the ACK, keep custody.
	_, _ = reply.Write([]byte{'L'})
	if state == windows.WAIT_OBJECT_0 {
		return nil
	}
	_, err = windows.WaitForSingleObject(process, windows.INFINITE)
	return err
}

func isGuardName(name string) bool {
	random, ok := strings.CutPrefix(name, guardPrefix)
	random, ext := strings.CutSuffix(random, ".exe")
	if !ok || !ext || len(random) != 26 {
		return false
	}
	for _, ch := range random {
		if !(ch >= 'A' && ch <= 'Z' || ch >= '2' && ch <= '7') {
			return false
		}
	}
	return true
}

func hasParentPipes() bool {
	parent := uint32(os.Getppid())
	if parent == 0 {
		return false
	}
	var writer, reader uint32
	return windows.GetNamedPipeClientProcessId(windows.Handle(os.Stdin.Fd()), &writer) == nil &&
		windows.GetNamedPipeServerProcessId(windows.Handle(os.Stdout.Fd()), &reader) == nil &&
		writer == parent && reader == parent
}

func openGuardedArtifact(dir string, key ed25519.PublicKey) (*wintrust.VerifiedFile, error) {
	// The GUI waits for 'R' before writing the second command. A bounded
	// reader handles even a truncated, malformed or oversized first frame.
	frame, err := bufio.NewReaderSize(os.Stdin, 2*update.MaxManifestBytes).ReadSlice('\n')
	if err != nil {
		return nil, errGuard
	}
	var req guardRequest
	if err := json.Unmarshal(frame, &req); err != nil {
		return nil, errGuard
	}
	m, err := update.VerifyManifest(req.Document, req.Signature, key, release.Version, req.Channel)
	if err != nil {
		return nil, errGuard
	}
	name := stagedFilename(m)
	if filepath.Ext(name) != ".exe" {
		return nil, errGuard
	}
	file, err := lockStagedArtifact(filepath.Join(dir, name), m)
	if err != nil {
		return nil, err
	}
	if file.FileID() != req.FileID {
		file.Close()
		return nil, errGuard
	}
	return file, nil
}

func readGuardByte(r io.Reader, want byte) error {
	var got [1]byte
	if _, err := io.ReadFull(r, got[:]); err != nil || got[0] != want {
		return errGuard
	}
	return nil
}
