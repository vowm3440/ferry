//go:build windows

package main

import (
	"os"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"ferry/internal/app"
	"ferry/internal/memctl"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"
)

var (
	windowUser32     = windows.NewLazySystemDLL("user32.dll")
	windowVisible    = windowUser32.NewProc("IsWindowVisible")
	windowIconic     = windowUser32.NewProc("IsIconic")
	windowForeground = windowUser32.NewProc("GetForegroundWindow")
	windowAncestor   = windowUser32.NewProc("GetAncestor")
	windowProcess    = windowUser32.NewProc("GetWindowThreadProcessId")
)

type wailsWindowAdapter struct{ win *application.WebviewWindow }

func (a *wailsWindowAdapter) ShowFocus() {
	application.InvokeSync(func() { a.win.UnMinimise(); a.win.Show().Focus() })
}
func (a *wailsWindowAdapter) HideWin()  { application.InvokeSync(func() { a.win.Hide() }) }
func (a *wailsWindowAdapter) CloseWin() { application.InvokeSync(func() { a.win.Close() }) }
func (a *wailsWindowAdapter) observe(h uintptr) windowPhase {
	if h == 0 {
		return windowHidden
	}
	var pid uint32
	windowProcess.Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid != uint32(os.Getpid()) {
		return windowHidden
	}
	vis, _, _ := windowVisible.Call(h)
	iconic, _, _ := windowIconic.Call(h)
	fg, _, _ := windowForeground.Call()
	return classifyHWND(h, vis != 0, iconic != 0, fg, func(w uintptr) uintptr {
		owner, _, _ := windowAncestor.Call(w, 3) // GA_ROOTOWNER includes child HWNDs and owned dialog chains.
		return owner
	})
}

func classifyHWND(hwnd uintptr, visible, iconic bool, foreground uintptr, rootOwner func(uintptr) uintptr) windowPhase {
	switch {
	case hwnd == 0 || !visible:
		return windowHidden
	case iconic:
		return windowMinimized
	case foreground == hwnd || foreground != 0 && rootOwner(foreground) == hwnd:
		return windowFocused
	default:
		return windowUnfocused
	}
}

func windowThemeForBootPreference(theme string) application.Theme {
	if theme == "light" {
		return application.Light
	}
	return application.Dark
}

func newDesktopWindowController(desktop *application.App, session *app.Session, hidden, lightweight bool, visibility func(uint64, bool)) *windowController {
	rt := windowRuntime{after: func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop }, memory: memctl.NewWebViewTree(), reclaim: memctl.ReclaimAsync, visibility: visibility}
	c := windowControllerWithRuntime(hidden, lightweight, rt, func(gen uint64, _ func() bool) managedWindow {
		theme, _ := session.BootPrefs()
		win := desktop.Window.NewWithOptions(application.WebviewWindowOptions{
			Name: "ferry-" + strconv.FormatUint(gen, 10), Title: "Ferry", Width: 1180, Height: 780, MinWidth: 900, MinHeight: 620,
			Frameless: true, Hidden: hidden, BackgroundColour: application.NewRGB(15, 18, 23), URL: "/",
			Windows: application.WindowsWindow{Theme: windowThemeForBootPreference(theme)},
		})
		hidden = false
		return &wailsWindowAdapter{win}
	})
	// Wails invokes OnCreate before Run, including synchronous re-creation from the tray.
	desktop.Window.OnCreate(c.attachLifecycle)
	if !hidden || !lightweight {
		c.ensureWindow()
	}
	return c
}

func (c *windowController) attachLifecycle(window application.Window) {
	win, ok := window.(*application.WebviewWindow)
	if !ok {
		return
	}
	gen, err := strconv.ParseUint(strings.TrimPrefix(win.Name(), "ferry-"), 10, 64)
	if err != nil || !strings.HasPrefix(win.Name(), "ferry-") {
		return
	}
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if c.handleClosing(gen) {
			e.Cancel()
		}
	})
	native := func(_ *application.WindowEvent) {
		c.syncNative(gen, func() uintptr {
			return application.InvokeSyncWithResult(func() uintptr { return uintptr(win.NativeWindow()) })
		})
	}
	for _, id := range []events.WindowEventType{events.Common.WindowRuntimeReady, events.Common.WindowMinimise, events.Common.WindowUnMinimise, events.Common.WindowRestore, events.Common.WindowFocus, events.Common.WindowLostFocus, events.Common.WindowHide, events.Common.WindowShow} {
		win.RegisterHook(id, native)
	}
	win.RegisterHook(events.Windows.WebViewNavigationCompleted, func(e *application.WindowEvent) { native(e); c.navigationCompleted(gen) })
}
