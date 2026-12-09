//go:build windows

package winsvc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/ipc"
	"ferry/internal/wintrust"
)

type recoverySCM struct {
	live, old registrationImage
	fail      string
}

func (s *recoverySCM) original() registrationImage        { return s.live }
func (s *recoverySCM) rewind(old registrationImage) error { s.old = old; return nil }
func (s *recoverySCM) stopOriginal() error                { s.live.Running = false; return nil }
func (s *recoverySCM) stopCandidate() error               { s.live.Running = false; return nil }
func (s *recoverySCM) activate(path, _ string, refresh bool) error {
	s.live.Command, s.live.Exists = path, true
	if !refresh {
		s.live.StartType = 2
	}
	if s.fail == "start" {
		return errors.New("SCM refused start")
	}
	s.live.Running = !refresh || s.old.Running
	return nil
}
func (s *recoverySCM) restore(bool) error { s.live = s.old; return nil }
func (s *recoverySCM) remove() error      { s.live = registrationImage{}; return nil }

func fixturePaths(dir string) ipc.InstallPaths {
	return ipc.InstallPaths{DataDir: dir, ServiceDir: filepath.Join(dir, "service"), ClientAuthDir: filepath.Join(dir, "client"),
		ServiceCorePath: filepath.Join(dir, "service", "ferry-core.exe"), ServiceMetaPath: filepath.Join(dir, "service", "meta"),
		ClientAuthPath: filepath.Join(dir, "client", "auth"), RuleSetsDir: filepath.Join(dir, "rulesets")}
}

func writeFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func privateFixtureDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "machine")
	lock, err := wintrust.PrivateStageDirectory(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	return dir
}

func TestCrashRecoveryRestoresBothProgramImagesAndCredentialPair(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		for interrupted := 0; interrupted <= 5; interrupted++ {
			dir := privateFixtureDir(t)
			paths := fixturePaths(dir)
			stage := filepath.Join(paths.ServiceDir, ".maintenance-fixture")
			f := &serviceFiles{dir: stage, paths: paths}
			p := &packageUpdate{installDir: filepath.Join(dir, "program")}
			p.stage = filepath.Join(p.installDir, ".ferry-package-fixture")
			for _, name := range []string{"Ferry.exe", "ferry-core.exe"} {
				f.changes = append(f.changes, fileChange{filepath.Join(p.installDir, name), filepath.Join(p.stage, name), filepath.Join(p.stage, name+".previous"), false, false})
			}
			for i, live := range []string{paths.ServiceCorePath, paths.ServiceMetaPath, paths.ClientAuthPath} {
				name := []string{"core", "meta", "auth"}[i]
				f.changes = append(f.changes, fileChange{live, filepath.Join(stage, "new-"+name), filepath.Join(stage, "old-"+name), false, false})
			}
			for _, c := range f.changes {
				writeFixture(t, c.candidate, "new-"+filepath.Base(c.live))
				if err := os.MkdirAll(filepath.Dir(c.live), 0700); err != nil {
					t.Fatal(err)
				}
				if !fresh {
					writeFixture(t, c.live, "old-"+filepath.Base(c.live))
				}
			}
			orig := registrationImage{Exists: !fresh, Running: !fresh, StartType: 3, Command: "old command", DACL: "old permissions"}
			s := &recoverySCM{old: orig, live: orig}
			j, err := prepareJournal(paths, f, maintenance{action: "repair-service", pkg: p}, orig, false)
			if err != nil || !j.valid(paths) {
				t.Fatalf("journal setup failed: %v", err)
			}
			j.protect = protectFixtureJournal
			if err := j.Prepared(); err != nil {
				t.Fatal(err)
			}
			s.stopOriginal()
			partial := &serviceFiles{changes: f.changes[:interrupted]}
			if err := partial.publish(); err != nil {
				t.Fatal(err)
			}
			if interrupted == 5 {
				s.activate("candidate command", "", false)
			}
			assertRecoveredFixture(t, paths, j, s, f, orig, fresh)
		}
	}
}

func assertRecoveredFixture(t *testing.T, p ipc.InstallPaths, old *journal, scm *recoverySCM, f *serviceFiles, orig registrationImage, fresh bool) {
	t.Helper()
	j, err := readJournal(old.path, p)
	if err != nil {
		t.Fatal(err)
	}
	j.protect = protectFixtureJournal
	if err := j.recover(p.ClientAuthDir, scm); err != nil {
		t.Fatal(err)
	}
	if err := j.recover(p.ClientAuthDir, scm); err != nil {
		t.Fatal("second recovery", err)
	}
	if err := j.finish(nil); err != nil {
		t.Fatal(err)
	}
	if scm.live != orig {
		t.Fatalf("SCM registration changed: %+v", scm.live)
	}
	for _, c := range f.changes {
		data, err := os.ReadFile(c.live)
		if fresh && !os.IsNotExist(err) || !fresh && (err != nil || string(data) != "old-"+filepath.Base(c.live)) {
			t.Fatalf("partial rollback at %s: %q %v", c.live, data, err)
		}
	}
	for _, path := range []string{j.path, j.Stage, j.PackageStage} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("left recovery artifact %s: %v", path, err)
		}
	}
}

// The private test directory belongs to the test user rather than LocalSystem.
func protectFixtureJournal(path string) error { return os.Chmod(path, 0600) }

func TestRecoveryKeepsBackupWhenLiveFileWasReplaced(t *testing.T) {
	dir := t.TempDir()
	live, backup := filepath.Join(dir, "live"), filepath.Join(dir, "backup")
	writeFixture(t, backup, "original")
	writeFixture(t, live, "other process")
	id, err := identityAt(backup)
	if err != nil {
		t.Fatal(err)
	}
	f := recordedFile{Live: live, Backup: backup, Old: id}
	if _, err := f.restorable(); err == nil {
		t.Fatal("accepted unknown replacement")
	}
	for path, want := range map[string]string{backup: "original", live: "other process"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatal("changed recovery material", path, err)
		}
	}
}
