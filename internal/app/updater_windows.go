//go:build windows

package app

import (
	"errors"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

type shellExecuteInfo struct {
	size, mask                        uint32
	window                            windows.Handle
	verb, file, parameters, directory *uint16
	show                              int32
	instance                          windows.Handle
	idList                            uintptr
	class                             *uint16
	classKey                          windows.Handle
	hotKey                            uint32
	icon, process                     windows.Handle
}

func silentInstallerParams() string { return "/S /LAUNCH" }

// ShellExecuteExW honors the installer's elevation manifest and returns a
// process handle for the guard to wait on, including across the UAC boundary.
func launchInstallerExecutable(path string) (windows.Handle, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if err != nil && !errors.Is(err, windows.Errno(1)) {
		return 0, err
	}
	defer windows.CoUninitialize()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(path))
	if err != nil {
		return 0, err
	}
	verb, _ := windows.UTF16PtrFromString("open")
	args, _ := windows.UTF16PtrFromString(silentInstallerParams())
	const noCloseProcess, noAsync, noUI = 0x40, 0x100, 0x400
	info := shellExecuteInfo{mask: noCloseProcess | noAsync | noUI, verb: verb, file: name, parameters: args, directory: dir, show: windows.SW_SHOWNORMAL}
	info.size = uint32(unsafe.Sizeof(info))
	r, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0, err
	}
	if info.process == 0 || info.process == windows.InvalidHandle {
		return 0, errors.New("安装程序未返回进程句柄")
	}
	return info.process, nil
}
