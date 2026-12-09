//go:build windows

package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"ferry/internal/release"
	"ferry/internal/update"
	"ferry/internal/wintrust"
)

func TestGuardOutlivesParentWithUserLevelNSISFixture(t *testing.T) {
	stage := filepath.Join(t.TempDir(), "updates")
	dir, err := wintrust.PrivateStageDirectory(stage, true)
	if err != nil {
		t.Fatal(err)
	}
	dir.Close()
	path := buildNSISFixture(t, stage)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := guardFixtureManifest(t, data)
	document, sig := m.SignedDocument()
	request, err := json.Marshal(guardRequest{Document: document, Signature: sig, Channel: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	exe := copyTemporaryParent(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	parent := exec.CommandContext(ctx, exe, "--test-nsis-update-parent")
	parent.Dir = stage
	parent.Stdin = bytes.NewReader(request)
	if out, err := parent.CombinedOutput(); err != nil {
		t.Fatalf("temporary GUI parent: %v %s", err, out)
	}
	if err := os.Rename(exe, exe+".replaced"); err != nil {
		t.Fatalf("guard kept the original GUI image locked: %v", err)
	}
	finish := filepath.Join(stage, "finish")
	t.Cleanup(func() { os.WriteFile(finish, nil, 0600) })
	awaitFixture(t, func() bool { _, err := os.Stat(filepath.Join(stage, "read-installer")); return err == nil })
	guards, _ := filepath.Glob(filepath.Join(stage, guardPrefix+"*.exe"))
	if len(guards) != 1 {
		t.Fatalf("independent guard missing after GUI parent exit: %v", guards)
	}
	if f, err := os.OpenFile(guards[0], os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Fatal("guard exited before installer")
	}
	if err := os.WriteFile(finish, nil, 0600); err != nil {
		t.Fatal(err)
	}
	awaitFixture(t, func() bool { _, err := os.Stat(filepath.Join(stage, "finished")); return err == nil })
	CleanupUpdateGuards(ctx, stage)
	if _, err := os.Lstat(guards[0]); !os.IsNotExist(err) {
		t.Fatalf("old guard was not reclaimed after restart: %v", err)
	}
}

func copyTemporaryParent(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	source, err := os.Open(exe)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	path := filepath.Join(t.TempDir(), "wp4-update-parent.exe")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(file, source)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("copy temporary parent: %v %v", err, closeErr)
	}
	return path
}

func runFixtureParent() error {
	var req guardRequest
	if err := json.NewDecoder(os.Stdin).Decode(&req); err != nil {
		return err
	}
	key := fixtureGuardKey().Public().(ed25519.PublicKey)
	m, err := update.VerifyManifest(req.Document, req.Signature, key, release.Version, req.Channel)
	if err != nil {
		return err
	}
	stage, err := os.Getwd()
	if err != nil {
		return err
	}
	file, err := lockStagedArtifact(filepath.Join(stage, stagedFilename(m)), m)
	if err != nil {
		return err
	}
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = defaultLaunchUpdate(ctx, file, m)
	return err
}

func awaitFixture(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for disposable installer fixture")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func buildNSISFixture(t *testing.T, stage string) string {
	t.Helper()
	compiler, err := exec.LookPath("makensis.exe")
	if err != nil {
		for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), `D:\Program Files (x86)`} {
			if path := filepath.Join(base, "NSIS", "makensis.exe"); filepath.IsAbs(path) {
				if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
					compiler = path
					break
				}
			}
		}
	}
	if compiler == "" {
		t.Skip("NSIS compiler unavailable for disposable user-level fixture")
	}
	// The fixture only reopens its PE and writes completion markers next to
	// itself. No service, registry, installed file or production NSIS script.
	const script = `Name "Ferry guard test"
OutFile "${OUTPUT}"
RequestExecutionLevel user
SilentInstall silent
AutoCloseWindow true
Section
FileOpen $0 "$EXEPATH" r
IfErrors done
FileReadByte $0 $1
FileClose $0
FileOpen $0 "$EXEDIR\read-installer" w
FileClose $0
StrCpy $2 0
wait:
IfFileExists "$EXEDIR\finish" done
Sleep 25
IntOp $2 $2 + 1
IntCmp $2 400 done wait done
done:
FileOpen $0 "$EXEDIR\finished" w
FileClose $0
SectionEnd`
	source := filepath.Join(t.TempDir(), "fixture.nsi")
	if err := os.WriteFile(source, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(stage, "Ferry-100.0.0.exe")
	if out, err := exec.Command(compiler, "/V2", "/DOUTPUT="+path, source).CombinedOutput(); err != nil {
		t.Fatalf("fixture compiler: %v %s", err, out)
	}
	return path
}
