//go:build windows

package winapps

import (
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                   = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows          = user32.NewProc("EnumWindows")
	procIsWindowVisible      = user32.NewProc("IsWindowVisible")
	procGetWindowThreadPID   = user32.NewProc("GetWindowThreadProcessId")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	enumWindowsOnce          sync.Once
	enumWindowsCallback      uintptr
	enumWindowsRunMu         sync.Mutex
	activeWindows            map[uint32]windowInfo
)

func collectWindowInfo() (map[uint32]windowInfo, error) {
	enumWindowsRunMu.Lock()
	defer enumWindowsRunMu.Unlock()
	collected := make(map[uint32]windowInfo)
	activeWindows = collected
	defer func() { activeWindows = nil }()
	enumWindowsOnce.Do(func() { enumWindowsCallback = syscall.NewCallback(enumWindowsCallbackProc) })
	result, _, callErr := procEnumWindows.Call(enumWindowsCallback, 0)
	if result == 0 && callErr != syscall.Errno(0) {
		return nil, callErr
	}
	return collected, nil
}

func enumWindowsCallbackProc(hwnd, _ uintptr) uintptr {
	visible, _, _ := procIsWindowVisible.Call(hwnd)
	if visible == 0 {
		return 1
	}
	var pid uint32
	procGetWindowThreadPID.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return 1
	}
	window := activeWindows[pid]
	window.HasWindow = true
	window.Title = preferredTitle(window.Title, readWindowTitle(hwnd))
	activeWindows[pid] = window
	return 1
}

func readWindowTitle(hwnd uintptr) string {
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length == 0 {
		return ""
	}
	if length > windows.MAX_LONG_PATH-1 {
		length = windows.MAX_LONG_PATH - 1
	}
	buffer := make([]uint16, int(length)+1)
	read, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if read == 0 {
		return ""
	}
	return strings.TrimSpace(windows.UTF16ToString(buffer[:read]))
}
