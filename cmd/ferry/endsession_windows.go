//go:build windows

package main

import (
	"context"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	endSessionUser32        = windows.NewLazySystemDLL("user32.dll")
	endSessionKernel32      = windows.NewLazySystemDLL("kernel32.dll")
	procEndRegisterClassExW = endSessionUser32.NewProc("RegisterClassExW")
	procEndCreateWindowExW  = endSessionUser32.NewProc("CreateWindowExW")
	procEndDestroyWindow    = endSessionUser32.NewProc("DestroyWindow")
	procEndGetMessageW      = endSessionUser32.NewProc("GetMessageW")
	procEndDispatchMessageW = endSessionUser32.NewProc("DispatchMessageW")
	procEndDefWindowProcW   = endSessionUser32.NewProc("DefWindowProcW")
	procEndPostMessageW     = endSessionUser32.NewProc("PostMessageW")
	procEndPostQuitMessage  = endSessionUser32.NewProc("PostQuitMessage")
	procEndGetModuleHandleW = endSessionKernel32.NewProc("GetModuleHandleW")

	endSessionClassOnce sync.Once
	endSessionWndCb     uintptr
	endSessionMu        sync.RWMutex
	endSessionHooks     = map[windows.Handle]func(){}
)

const (
	wmEndClose           = 0x0010
	wmEndQueryEndSession = 0x0011
	wmEndSession         = 0x0016
	wsExEndToolWindow    = 0x00000080
)

type endSessionWndClassExW struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type endSessionMsg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	PtX     int32
	PtY     int32
}

// watchEndSession creates a hidden top-level tool window to intercept Windows
// logoff/shutdown broadcasts (WM_QUERYENDSESSION / WM_ENDSESSION) and synchronously
// restore system proxy settings before Windows terminates the process.
func watchEndSession(ctx context.Context, onEnd func()) {
	if onEnd == nil {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hwnd := createEndSessionWindow()
	if hwnd == 0 {
		return
	}
	endSessionMu.Lock()
	endSessionHooks[hwnd] = onEnd
	endSessionMu.Unlock()
	defer func() {
		endSessionMu.Lock()
		delete(endSessionHooks, hwnd)
		endSessionMu.Unlock()
		procEndDestroyWindow.Call(uintptr(hwnd))
	}()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			procEndPostMessageW.Call(uintptr(hwnd), wmEndClose, 0, 0)
		case <-done:
		}
	}()
	var msg endSessionMsg
	for {
		ret, _, _ := procEndGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			return
		}
		procEndDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func createEndSessionWindow() windows.Handle {
	className, _ := windows.UTF16PtrFromString("FerryEndSessionWnd")
	hInst, _, _ := procEndGetModuleHandleW.Call(0)
	endSessionClassOnce.Do(func() {
		endSessionWndCb = syscall.NewCallback(endSessionWindowProc)
		wc := endSessionWndClassExW{
			Size:      uint32(unsafe.Sizeof(endSessionWndClassExW{})),
			WndProc:   endSessionWndCb,
			Instance:  windows.Handle(hInst),
			ClassName: className,
		}
		procEndRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	hwnd, _, _ := procEndCreateWindowExW.Call(
		wsExEndToolWindow, uintptr(unsafe.Pointer(className)), 0, 0, 0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	return windows.Handle(hwnd)
}

func endSessionWindowProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmEndClose:
		procEndPostQuitMessage.Call(0)
		return 0
	case wmEndQueryEndSession:
		return 1
	case wmEndSession:
		if wParam != 0 {
			endSessionMu.RLock()
			fn := endSessionHooks[windows.Handle(hwnd)]
			endSessionMu.RUnlock()
			if fn != nil {
				fn()
			}
		}
		return 0
	}
	ret, _, _ := procEndDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}
