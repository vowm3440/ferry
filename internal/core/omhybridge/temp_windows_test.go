package omhybridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"ferry/internal/spec"
	"golang.org/x/sys/windows"
)

func TestServiceChildReadsButCannotWriteYAML(t *testing.T) {
	privateTestRoot(t)
	p, eps, err := startClients(t.Context(), fakeConfig(t), []spec.Node{clientNode("restricted", "restricted", nil)}, true)
	if err != nil {
		t.Fatal(err)
	}
	checkParallelClose(t, startResult{p, eps, nil})
}

func TestPrivateConfigDACL(t *testing.T) {
	privateTestRoot(t)
	for _, restricted := range []bool{false, true} {
		run, err := newRunDir(restricted)
		if err != nil {
			t.Fatal(err)
		}
		defer run.close()
		path, err := run.write(0, []byte("fixture"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{run.path, path} {
			checkDACL(t, p, restricted)
		}
	}
}

func checkDACL(t *testing.T, path string, restricted bool) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("inheritable DACL")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		t.Fatal("missing DACL")
	}
	const fullControl = 0x1f01ff
	want := map[string]uint32{user.User.Sid.String(): fullControl, "S-1-5-18": fullControl, "S-1-5-32-544": fullControl}
	if restricted {
		want["S-1-5-12"] = windows.FILE_GENERIC_READ
	}
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil || ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 {
			t.Fatal("unexpected ACE")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if want[sid] != uint32(ace.Mask) {
			t.Fatalf("unexpected permissions %s: %x", sid, ace.Mask)
		}
		delete(want, sid)
	}
	if len(want) != 0 {
		t.Fatal("incomplete DACL")
	}
}

func TestRejectReparsePoints(t *testing.T) {
	root := privateTestRoot(t)
	target := t.TempDir()
	file := filepath.Join(target, "omhy-0.yaml")
	if err := os.WriteFile(file, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	junction := func(path string) {
		t.Helper()
		if err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", path, target).Run(); err != nil {
			t.Fatal(err)
		}
	}
	junction(root)
	if d, err := newRunDir(false); err == nil {
		d.close()
		t.Fatal("accepted runtime root junction")
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	d, err := newRunDir(false)
	if err != nil {
		t.Fatal(err)
	}
	if err = d.close(); err != nil {
		t.Fatal(err)
	}
	junction(d.path)
	old := time.Now().Add(-48 * time.Hour)
	if err = os.Chtimes(target, old, old); err != nil {
		t.Fatal(err)
	}
	if err = SweepStaleTempDirs(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(file); err != nil {
		t.Fatal("sweep followed junction")
	}
}
