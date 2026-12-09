//go:build windows

package winsvc

import (
	"errors"
	"ferry/internal/ipc"
	"os"
	"path/filepath"
	"testing"
)

type fixtureSCM struct {
	existed, wasRunning, registered, running bool
	command, original, fail                  string
	deleted                                  int
}

func (s *fixtureSCM) stopOriginal() error {
	if s.fail == "stop" {
		return errors.New("stop refused")
	}
	s.running = false
	return nil
}
func (s *fixtureSCM) activate(path, _ string, refresh bool) error {
	s.registered = true
	s.command = path
	if s.fail == "config" {
		return errors.New("configuration refused")
	}
	if s.fail == "start" {
		return errors.New("start refused")
	}
	s.running = !refresh || s.wasRunning
	return nil
}
func (s *fixtureSCM) stopCandidate() error { s.running = false; return nil }
func (s *fixtureSCM) restore(bool) error {
	if s.fail == "rollback" {
		return errors.New("SCM busy")
	}
	s.registered, s.running, s.command = s.existed, s.wasRunning, s.original
	return nil
}
func (s *fixtureSCM) remove() error {
	if s.fail == "delete" {
		return errors.New("delete refused")
	}
	s.deleted++
	s.registered = false
	return nil
}

type fixtureCheckpoints struct{ prepared, applied func() error }

func (f fixtureCheckpoints) Prepared() error { return f.prepared() }
func (f fixtureCheckpoints) Applied() error  { return f.applied() }

func transactionFiles(t *testing.T, existing, remove bool) *serviceFiles {
	t.Helper()
	dir := t.TempDir()
	files := &serviceFiles{dir: dir}
	for _, name := range []string{"core", "meta", "auth"} {
		c := fileChange{live: filepath.Join(dir, name), backup: filepath.Join(dir, name+".backup")}
		if existing {
			if err := os.WriteFile(c.live, []byte("old-"+name), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if !remove {
			c.candidate = filepath.Join(dir, name+".new")
			if err := os.WriteFile(c.candidate, []byte("new-"+name), 0600); err != nil {
				t.Fatal(err)
			}
		}
		files.changes = append(files.changes, c)
	}
	files.paths.ServiceCorePath = files.changes[0].live
	return files
}

func TestMaintenanceRollsBackEveryPublishedFileAndSCMState(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, phase := range []string{"stage", "stop", "second-credential", "config", "start", "relaunch", "delete"} {
			t.Run(phase, func(t *testing.T) {
				remove := phase == "delete"
				action := "repair-service"
				if remove {
					action = "uninstall-service"
				}
				s := &fixtureSCM{existed: existing, wasRunning: existing, registered: existing, running: existing, original: "old", command: "old", fail: phase}
				f := transactionFiles(t, existing, remove)
				h := fixtureCheckpoints{prepared: func() error { return nil }, applied: func() error { return nil }}
				switch phase {
				case "stage":
					h.prepared = func() error { return errors.New("staging failed") }
				case "second-credential":
					if err := os.Remove(f.changes[2].candidate); err != nil {
						t.Fatal(err)
					}
				case "relaunch":
					h.applied = func() error { return errors.New("failed GUI handoff") }
				}
				if err := applyChange(f, s, h, "fixture", action); err == nil || errors.Is(err, ipc.ErrServiceOutcomeUnknown) {
					t.Fatalf("resolved failure = %v", err)
				}
				if s.registered != existing || s.running != existing || s.command != "old" || s.deleted != 0 {
					t.Fatalf("SCM rollback failed %+v", s)
				}
				for _, c := range f.changes {
					got, err := os.ReadFile(c.live)
					if existing && (err != nil || string(got) != "old-"+filepath.Base(c.live)) {
						t.Fatalf("did not restore %s", c.live)
					}
					if !existing && !os.IsNotExist(err) {
						t.Fatalf("left fresh artifact %s", c.live)
					}
				}
			})
		}
	}
}

func TestMaintenanceRollbackFailureIsUnconfirmed(t *testing.T) {
	s := &fixtureSCM{existed: true, wasRunning: true, registered: true, running: true, fail: "rollback"}
	f := transactionFiles(t, true, false)
	h := fixtureCheckpoints{prepared: func() error { return nil }, applied: func() error { return errors.New("late cancel") }}
	if err := applyChange(f, s, h, "fixture", "repair-service"); !errors.Is(err, ipc.ErrServiceOutcomeUnknown) {
		t.Fatalf("unknown rollback claimed settled: %v", err)
	}
}

func TestMaintenanceCommitsOnlyAfterGUIAndKeepsStoppedRefreshStopped(t *testing.T) {
	for _, action := range []string{"install-service", "repair-service", "refresh-installed-service", "uninstall-service"} {
		t.Run(action, func(t *testing.T) {
			remove := action == "uninstall-service"
			exists := action != "install-service"
			running := exists && action != "refresh-installed-service"
			s := &fixtureSCM{existed: exists, wasRunning: running, registered: exists, running: running, original: "old", command: "old"}
			f := transactionFiles(t, exists, remove)
			h := fixtureCheckpoints{prepared: func() error {
				if s.running != running || s.command != "old" {
					t.Fatal("disrupted original before readiness")
				}
				return nil
			}, applied: func() error {
				if s.deleted != 0 {
					t.Fatal("deleted registration before GUI commit")
				}
				return nil
			}}
			if err := applyChange(f, s, h, "fixture", action); err != nil {
				t.Fatal(err)
			}
			if s.registered == remove || s.running != (action == "install-service" || action == "repair-service") {
				t.Fatalf("unexpected final SCM state %+v", s)
			}
			for _, c := range f.changes {
				got, err := os.ReadFile(c.live)
				if remove && !os.IsNotExist(err) || !remove && (err != nil || string(got) != "new-"+filepath.Base(c.live)) {
					t.Fatalf("bad commit for %s", c.live)
				}
			}
		})
	}
}

func TestCanRemediateACLPolicy(t *testing.T) {
	for action, want := range map[string]bool{
		"install-service":           true,
		"repair-service":            true,
		"uninstall-service":         true,
		"refresh-installed-service": false,
		"":                          false,
	} {
		if got := canRemediateACL(action); got != want {
			t.Errorf("canRemediateACL(%q) = %v, want %v", action, got, want)
		}
	}
}
