//go:build windows

package winsvc

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ferry/internal/ipc"
	"ferry/internal/xraypin"
)

func TestPackagePublishesBothVerifiedImagesOrRestoresBoth(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		root := privateFixtureDir(t)
		src, dst := filepath.Join(root, "payload"), filepath.Join(root, "program")
		for _, name := range []string{"Ferry.exe", "ferry-core.exe"} {
			writeFixture(t, filepath.Join(src, name), "new-"+name)
			writeFixture(t, filepath.Join(dst, name), "old-"+name)
		}
		p, err := stagePackage(filepath.Join(src, "ferry-core.exe"), dst)
		if err != nil {
			t.Fatal(err)
		}
		if corrupt {
			writeFixture(t, p.changes[1].candidate, "unexpected bytes")
		}
		f := &serviceFiles{changes: p.changes}
		h := fixtureCheckpoints{prepared: func() error { return nil }, applied: p.Applied}
		err = publishPackage(f, h)
		if (err != nil) != corrupt || errors.Is(err, ipc.ErrServiceOutcomeUnknown) {
			t.Fatalf("publication error when corrupt=%v: %v", corrupt, err)
		}
		want := "new-"
		if corrupt {
			want = "old-"
		}
		for _, c := range f.changes {
			if data, err := os.ReadFile(c.live); err != nil || string(data) != want+filepath.Base(c.live) {
				t.Fatalf("inconsistent installed image %s: %q %v", c.live, data, err)
			}
		}
		if err := removePackageStage(p.stage, p.stageID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInterruptedUninstallSettlesDeletionOrRestoresAuthAndRules(t *testing.T) {
	for _, deleted := range []bool{false, true} {
		p, f := uninstallFixture(t)
		old := registrationImage{Exists: true, Running: true, StartType: 4, Command: "original", DACL: "original rights"}
		s := &recoverySCM{live: old}
		j, err := prepareJournal(p, f, maintenance{action: "uninstall-service"}, old, false)
		if err != nil {
			t.Fatal(err)
		}
		j.protect = protectFixtureJournal
		if err := j.Prepared(); err != nil {
			t.Fatal(err)
		}
		s.stopOriginal()
		if err := f.publish(); err != nil {
			t.Fatal(err)
		}
		if err := j.Applied(); err != nil {
			t.Fatal(err)
		}
		if deleted {
			s.remove()
		}
		disk, err := readJournal(j.path, p)
		if err != nil {
			t.Fatal(err)
		}
		disk.protect = protectFixtureJournal
		if err := disk.recover(p.ClientAuthDir, s); err != nil {
			t.Fatal(err)
		}
		if err := disk.finish(nil); err != nil {
			t.Fatal(err)
		}
		if !deleted && s.live != old || deleted && s.live.Exists {
			t.Fatal("wrong final registration", s.live)
		}
		for _, c := range f.changes {
			file := c.live
			if file == p.RuleSetsDir {
				file = filepath.Join(file, "cache", "rule")
			}
			data, err := os.ReadFile(file)
			if deleted && !os.IsNotExist(err) || !deleted && (err != nil || string(data) != filepath.Base(c.backup)) {
				t.Fatal("wrong restored file", file, err)
			}
		}
	}
}

func uninstallFixture(t *testing.T) (ipc.InstallPaths, *serviceFiles) {
	t.Helper()
	p := fixturePaths(privateFixtureDir(t))
	stage := filepath.Join(p.ServiceDir, ".maintenance-fixture")
	if err := os.MkdirAll(stage, 0700); err != nil {
		t.Fatal(err)
	}
	f := &serviceFiles{dir: stage, paths: p}
	for path, name := range map[string]string{p.ServiceCorePath: "old-core", p.ServiceMetaPath: "old-meta", p.ClientAuthPath: "old-auth", p.RuleSetsDir: "old-rulesets"} {
		file := path
		if path == p.RuleSetsDir {
			file = filepath.Join(path, "cache", "rule")
		}
		writeFixture(t, file, name)
		f.changes = append(f.changes, fileChange{live: path, backup: filepath.Join(stage, name)})
	}
	return p, f
}

func TestRecoveryRestoresInterruptionBetweenBackupAndReplacement(t *testing.T) {
	root := privateFixtureDir(t)
	live, backup := filepath.Join(root, "auth"), filepath.Join(root, "old-auth")
	writeFixture(t, live, "paired token")
	old, err := identityAt(live)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(live, backup); err != nil {
		t.Fatal(err)
	}
	change, err := (recordedFile{Live: live, Backup: backup, Old: old}).restorable()
	if err != nil {
		t.Fatal(err)
	}
	if err := (&serviceFiles{changes: []fileChange{change}}).restore(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(live); err != nil || string(data) != "paired token" {
		t.Fatal("lost paired token", err)
	}
}

func TestFreshRecoveryNeverDeletesARegistrationClaimedByAnotherInstaller(t *testing.T) {
	path := filepath.Join(privateFixtureDir(t), "ferry-core.exe")
	writeFixture(t, path, "new core")
	id, err := identityAt(path)
	if err != nil {
		t.Fatal(err)
	}
	j := &journal{maintenanceRecord: maintenanceRecord{Phase: journalConflict,
		Files: []recordedFile{{Live: path, Backup: path + ".previous", Next: id}}}}
	foreign := registrationImage{Exists: true, Running: true, Command: "foreign command"}
	s := &recoverySCM{live: foreign}
	if err := j.recover("", s); err == nil || s.live != foreign {
		t.Fatal("interfered with unrelated registration", err, s.live)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new core" {
		t.Fatal("removed data still bound to service", err)
	}
	s.live = registrationImage{}
	if err := j.recover("", s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("fresh file survived reconciliation", err)
	}
}

func TestStageBundledOMHYVerifiesHashAndSkipsAbsentOrMismatched(t *testing.T) {
	root := privateFixtureDir(t)
	srcDir := filepath.Join(root, "src")
	dstDir := filepath.Join(root, "svc")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		t.Fatal(err)
	}
	core := filepath.Join(srcDir, "ferry-core.exe")
	writeFixture(t, core, "core-bytes")
	dst := filepath.Join(dstDir, xraypin.BundledOMHYFilename)
	payload := []byte("bundled-omhy-test-bytes")
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	// Absent sibling skips gracefully.
	if ok, err := stageBundledOMHYWith(core, dst, "S-1-5-21-1", wantHash, nil); err != nil || ok {
		t.Fatalf("absent OMHY expected (false, nil), got (%v, %v)", ok, err)
	}

	// Mismatched sibling skips gracefully without leaving destination file behind.
	srcOMHY := filepath.Join(srcDir, xraypin.BundledOMHYFilename)
	writeFixture(t, srcOMHY, "wrong-bytes")
	if ok, err := stageBundledOMHYWith(core, dst, "S-1-5-21-1", wantHash, nil); err != nil || ok {
		t.Fatalf("mismatched OMHY expected (false, nil), got (%v, %v)", ok, err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("mismatched OMHY left staged artifact: %v", err)
	}

	// Matching sibling stages atomically and invokes ACL protection.
	writeFixture(t, srcOMHY, string(payload))
	protected := false
	ok, err := stageBundledOMHYWith(core, dst, "S-1-5-21-1", wantHash, func(path, sid string) error {
		protected = path == dst && sid == "S-1-5-21-1"
		return nil
	})
	if err != nil || !ok || !protected {
		t.Fatalf("matching OMHY staging failed: ok=%v protected=%v err=%v", ok, protected, err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != string(payload) {
		t.Fatalf("staged OMHY content mismatch: %q %v", got, err)
	}

	// Optional package staging behaves identically and journal validates service + package OMHY entries.
	stageDir := filepath.Join(root, ".ferry-package-test")
	if err := os.MkdirAll(stageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	change, digest, stagedPkg, err := stageOptionalPackageOMHY(core, root, stageDir, wantHash)
	if err != nil || !stagedPkg || digest != wantHash || filepath.Base(change.live) != xraypin.BundledOMHYFilename {
		t.Fatalf("package OMHY staging failed: staged=%v digest=%q err=%v", stagedPkg, digest, err)
	}
	p := fixturePaths(privateFixtureDir(t))
	svcStage := filepath.Join(p.ServiceDir, ".maintenance-omhy")
	j := &journal{maintenanceRecord: maintenanceRecord{
		Version: 1, Phase: journalApplying, Stage: svcStage, PackageStage: stageDir,
		PackageID: diskIdentity{Exists: true},
		Files: []recordedFile{
			{Live: filepath.Join(root, "Ferry.exe"), Backup: filepath.Join(stageDir, "Ferry.exe.previous")},
			{Live: filepath.Join(root, "ferry-core.exe"), Backup: filepath.Join(stageDir, "ferry-core.exe.previous")},
			{Live: change.live, Backup: change.backup},
			{Live: p.ServiceCorePath, Backup: filepath.Join(svcStage, "old-core")},
			{Live: p.ServiceMetaPath, Backup: filepath.Join(svcStage, "old-meta")},
			{Live: p.ClientAuthPath, Backup: filepath.Join(svcStage, "old-auth")},
			{Live: serviceOMHYPath(p), Backup: filepath.Join(svcStage, "old-omhy")},
		},
	}}
	if !j.valid(p) {
		t.Fatal("journal rejected valid service + package oh-my-hysteria.exe entries")
	}
}
