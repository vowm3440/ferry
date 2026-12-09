//go:build windows

// Package reghive provides filesystem-backed private registry handles for Windows tests.
package reghive

import (
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var loadAppKey = windows.NewLazySystemDLL("advapi32.dll").NewProc("RegLoadAppKeyW")

// New creates an empty application hive, private to this process, in a test directory.
func New(t testing.TB) registry.Key {
	t.Helper()
	path, err := windows.UTF16PtrFromString(filepath.Join(t.TempDir(), "registry.hiv"))
	if err != nil {
		t.Fatal(err)
	}
	var root registry.Key
	const regProcessAppKey = 1
	status, _, _ := loadAppKey.Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&root)), registry.ALL_ACCESS, regProcessAppKey, 0)
	if status != 0 {
		t.Fatalf("load private registry hive: %v", syscall.Errno(status))
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return root
}
