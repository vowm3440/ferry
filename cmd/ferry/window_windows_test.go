//go:build windows

package main

import (
	"testing"
	"time"

	"ferry/internal/ipc"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type fakeManagedWindow struct {
	state   windowPhase
	shown   int
	focused int
	hidden  int
	closed  int
	onClose func() bool // returns true if close was cancelled
}

func (f *fakeManagedWindow) ShowFocus()                    { f.shown++; f.focused++; f.state = windowFocused }
func (f *fakeManagedWindow) observe(_ uintptr) windowPhase { return f.state }
func (f *fakeManagedWindow) HideWin()                      { f.hidden++; f.state = windowHidden }
func (f *fakeManagedWindow) CloseWin() {
	if f.onClose != nil && f.onClose() {
		return
	}
	f.closed++
}

func TestLightweightWindowControllerLifecycle(t *testing.T) {
	created := 0
	var lastWin *fakeManagedWindow
	ctrl := newWindowController(true, true, (&fakeWindowClock{}).runtime(&fakeWindowMemory{}), func(_ uint64, attachClose func() bool) managedWindow {
		created++
		w := &fakeManagedWindow{onClose: attachClose}
		lastWin = w
		return w
	})

	// StartMinimized + Lightweight: zero WebView2 windows created at boot.
	if created != 0 || !ctrl.IsHidden() || !ctrl.IsLightweight() {
		t.Fatalf("expected deferred window creation on minimized lightweight boot: created=%d hidden=%v", created, ctrl.IsHidden())
	}

	// Tray Show creates WebView2 on demand.
	ctrl.Show()
	if created != 1 || ctrl.IsHidden() || lastWin.shown != 1 {
		t.Fatalf("expected 1 window created and shown: created=%d hidden=%v", created, ctrl.IsHidden())
	}

	// Closing in lightweight mode allows real close (destroying WebView2) instead of hiding.
	lastWin.CloseWin()
	if lastWin.closed != 1 || lastWin.hidden != 0 || !ctrl.IsHidden() {
		t.Fatalf("expected lightweight close to destroy window: closed=%d hidden=%d isHidden=%v", lastWin.closed, lastWin.hidden, ctrl.IsHidden())
	}

	// Showing again recreates a fresh WebView2 window.
	ctrl.Show()
	if created != 2 || ctrl.IsHidden() {
		t.Fatalf("expected second window created after lightweight destroy: created=%d", created)
	}

	// Turning lightweight OFF makes close hide the window without destroying it.
	ctrl.SetLightweight(false)
	winBeforeHide := lastWin
	winBeforeHide.CloseWin()
	if winBeforeHide.closed != 0 || winBeforeHide.hidden != 1 || !ctrl.IsHidden() {
		t.Fatalf("expected non-lightweight close to hide window: closed=%d hidden=%d", winBeforeHide.closed, winBeforeHide.hidden)
	}

	// Turning lightweight ON while already hidden immediately destroys the hidden WebView2!
	ctrl.SetLightweight(true)
	if winBeforeHide.closed != 1 {
		t.Fatalf("expected enabling lightweight while hidden to destroy cached window, closed=%d", winBeforeHide.closed)
	}

	// Quitting never cancels window close even when lightweight is false.
	ctrl.Show()
	ctrl.SetLightweight(false)
	ctrl.MarkQuitting()
	lastWin.CloseWin()
	if lastWin.closed != 1 {
		t.Fatalf("expected quitting to allow real close, closed=%d", lastWin.closed)
	}
}

func TestWindowThemeUsesExplicitBootPreference(t *testing.T) {
	for _, tc := range []struct {
		preference string
		want       application.Theme
	}{
		{"light", application.Light}, {"dark", application.Dark}, {"system", application.Dark}, {"invalid", application.Dark},
	} {
		if got := windowThemeForBootPreference(tc.preference); got != tc.want {
			t.Fatalf("theme for %q = %v, want %v", tc.preference, got, tc.want)
		}
	}
}

func TestTrayLabelsBilingual(t *testing.T) {
	zh := trayLabelsFor("zh-CN")
	if zh.show != "显示 Ferry" || zh.start != "启动内核" || zh.quit != "退出 Ferry" {
		t.Fatalf("unexpected zh tray labels: %+v", zh)
	}
	en := trayLabelsFor("en-US")
	if en.show != "Show Ferry" || en.start != "Start Core" || en.quit != "Quit Ferry" {
		t.Fatalf("unexpected en tray labels: %+v", en)
	}
}

func TestTrafficThrottleRules(t *testing.T) {
	th := newTrafficThrottle()
	now := time.Unix(1000, 0)
	decide := func(page string, traffic ipc.Traffic) (ipc.Traffic, bool) {
		now = now.Add(time.Second)
		return th.Decide(page, traffic, now)
	}
	active := ipc.Traffic{Up: 1024, Down: 2048, ActiveConns: 3, UpHistory: []int64{1024}, DownHistory: []int64{2048}}
	// Overview with traffic keeps strict 1 Hz.
	for i := 0; i < 3; i++ {
		out, ok := decide("overview", active)
		if !ok || out.Summary || len(out.UpHistory) != 1 {
			t.Fatalf("tick %d: expected full 1Hz traffic on overview, got ok=%v out=%+v", i, ok, out)
		}
	}
	// Overview with unchanged zero traffic sleeps to a 10-second heartbeat.
	zero := ipc.Traffic{ActiveConns: 3, UpHistory: []int64{0, 0}, DownHistory: []int64{0, 0}}
	if _, ok := decide("overview", zero); !ok {
		t.Fatal("first all-zero tick should emit to clear graph")
	}
	for i := 1; i < 10; i++ {
		if _, ok := decide("overview", zero); ok {
			t.Fatalf("idle tick %d should be suppressed", i)
		}
	}
	if _, ok := decide("overview", zero); !ok {
		t.Fatal("10th idle tick should emit heartbeat")
	}
	// Non-overview emits compact summary without histories.
	out, ok := decide("nodes", active)
	if !ok || !out.Summary || len(out.UpHistory) != 0 || out.TopApps != nil {
		t.Fatalf("expected compact summary on nodes page, got ok=%v out=%+v", ok, out)
	}
}

func TestIdleHeartbeatMeasuresWallTimeAcrossUnfocusedSamples(t *testing.T) {
	th := newTrafficThrottle()
	now := time.Unix(1000, 0)
	for sec := 0; sec <= 12; sec += 2 {
		_, emit := th.Decide("overview", ipc.Traffic{}, now.Add(time.Duration(sec)*time.Second))
		if emit != (sec == 0 || sec == 10) {
			t.Fatalf("after %ds, emit %v", sec, emit)
		}
	}
}
