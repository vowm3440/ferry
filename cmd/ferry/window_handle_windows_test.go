//go:build windows

package main

import "testing"

type pendingHWNDWindow struct{ fakeManagedWindow }

func (w *pendingHWNDWindow) observe(hwnd uintptr) windowPhase {
	if hwnd == 100 || hwnd == 200 {
		return windowFocused
	}
	return windowHidden
}

func TestControllerPublishesHWNDOnlyFromCurrentNativeGeneration(t *testing.T) {
	var win *pendingHWNDWindow
	c := newWindowController(false, true, (&fakeWindowClock{}).runtime(&fakeWindowMemory{}), func(_ uint64, close func() bool) managedWindow {
		win = &pendingHWNDWindow{fakeManagedWindow{onClose: close}}
		return win
	})
	old := c.snapshot().generation
	for range 5 {
		if !c.IsHidden() {
			t.Fatal("background observer used the HWND before the UI published it")
		}
	}
	// The UI-thread read is delayed while the original window is destroyed and a new one opens.
	// Re-entering the controller in the read also checks that no state lock spans the UI dispatch.
	c.syncNative(old, func() uintptr { win.CloseWin(); c.Show(); return 100 })
	now := c.snapshot()
	if old == now.generation || !c.IsHidden() {
		t.Fatal("late HWND attached to replacement window")
	}
	c.syncNative(now.generation, func() uintptr { return 200 })
	if !c.IsFocused() {
		t.Fatal("current post-creation HWND did not become visible")
	}
	c.syncNative(old, func() uintptr { t.Fatal("retired window should never dispatch to UI"); return 0 })
	c.syncNative(now.generation, func() uintptr { t.Fatal("background observations must reuse the published HWND"); return 0 })
}
