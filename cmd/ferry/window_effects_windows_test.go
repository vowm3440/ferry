//go:build windows

package main

import (
	"slices"
	"testing"
	"time"
)

type fakeWindowTimer struct {
	delay time.Duration
	run   func()
}
type fakeWindowClock struct{ timers []fakeWindowTimer }

func (f *fakeWindowClock) runtime(m *fakeWindowMemory) windowRuntime {
	return windowRuntime{after: func(d time.Duration, cb func()) func() bool {
		f.timers = append(f.timers, fakeWindowTimer{d, cb})
		return func() bool { return false }
	}, memory: m, reclaim: func() {}}
}
func (f *fakeWindowClock) pop(t *testing.T, d time.Duration) func() {
	t.Helper()
	i := slices.IndexFunc(f.timers, func(task fakeWindowTimer) bool { return task.delay == d })
	if i < 0 {
		t.Fatalf("missing timer %v in %+v", d, f.timers)
	}
	fn := f.timers[i].run
	f.timers = slices.Delete(f.timers, i, i+1)
	return fn
}

type fakeWindowMemory struct {
	trims, enables, restores int
	enabled                  bool
	onEnable                 func()
}

func (m *fakeWindowMemory) Trim(eligible func() bool) {
	if eligible() {
		m.trims++
	}
}
func (m *fakeWindowMemory) EnableEco(eligible func() bool) {
	if eligible() {
		m.enables++
		if m.onEnable != nil {
			m.onEnable()
		}
		m.enabled = true
	}
}
func (m *fakeWindowMemory) Restore() bool {
	if m.enabled {
		m.restores++
		m.enabled = false
	}
	return false
}

func TestWindowCallbacksTimersAndCompensatedRestore(t *testing.T) {
	mem, clock := &fakeWindowMemory{}, &fakeWindowClock{}
	var win *fakeManagedWindow
	c := newWindowController(false, true, clock.runtime(mem), func(_ uint64, close func() bool) managedWindow {
		win = &fakeManagedWindow{onClose: close, state: windowFocused}
		return win
	})
	first := c.snapshot()
	c.navigationCompleted(first.generation)
	startup := clock.pop(t, 4*time.Second)
	win.state = windowMinimized
	c.observe(first.generation)
	minimize := clock.pop(t, 1500*time.Millisecond)
	// Native focus is already back; a delayed native minimize message cannot override it.
	win.state = windowFocused
	minimize()
	if !c.IsFocused() || mem.trims != 0 {
		t.Fatal("stale minimize effect", mem)
	}
	win.CloseWin()
	c.Show()
	next := c.snapshot()
	c.observe(first.generation)
	c.navigationCompleted(first.generation)
	startup()
	if next.generation == first.generation || !c.IsFocused() || mem.trims != 0 {
		t.Fatal("old window work leaked", mem)
	}
	c.navigationCompleted(next.generation)
	// Skip abandoned callbacks with the old epoch and deliver the new startup timer.
	for len(clock.timers) > 0 {
		task := clock.timers[0]
		clock.timers = clock.timers[1:]
		task.run()
	}
	if mem.trims != 1 {
		t.Fatal("startup trims", mem.trims)
	}
	win.state = windowMinimized
	c.observe(next.generation)
	mem.onEnable = func() { win.state = windowFocused; c.observe(next.generation) }
	clock.pop(t, 1500*time.Millisecond)()
	if mem.enabled || mem.enables != 1 || mem.restores != 1 {
		t.Fatal("overtaken EcoQoS effect was not compensated", mem)
	}
}

func TestWindowIdleTrimOnlyDuringSameUnfocusedEpoch(t *testing.T) {
	mem, clock := &fakeWindowMemory{}, &fakeWindowClock{}
	win := &fakeManagedWindow{state: windowFocused}
	c := newWindowController(false, false, clock.runtime(mem), func(_ uint64, close func() bool) managedWindow { win.onClose = close; return win })
	g := c.snapshot().generation
	win.state = windowUnfocused
	c.observe(g)
	stale := clock.pop(t, time.Minute)
	win.state = windowFocused
	c.observe(g)
	win.state = windowUnfocused
	c.observe(g)
	stale()
	if mem.trims != 0 {
		t.Fatal("old idle period charged to new blur")
	}
	clock.pop(t, time.Minute)()
	clock.pop(t, 5*time.Minute)()
	if mem.trims != 2 {
		t.Fatal(mem)
	}
	win.state = windowHidden
	clock.pop(t, 5*time.Minute)()
	if mem.trims != 2 || !c.IsSuspended() {
		t.Fatal("native hide did not suppress idle work")
	}
}

func TestNativeWindowChecksOwnedModalAndIconicBeforeFocus(t *testing.T) {
	const hwnd, dialog, other = uintptr(111), uintptr(222), uintptr(333)
	owner := func(w uintptr) uintptr {
		if w == dialog {
			return hwnd
		}
		return w
	}
	for _, tc := range []struct {
		visible, iconic bool
		fg              uintptr
		want            windowPhase
	}{
		{true, false, hwnd, windowFocused}, {true, false, dialog, windowFocused}, {true, false, other, windowUnfocused},
		{true, false, 0, windowUnfocused}, {true, true, hwnd, windowMinimized}, {false, true, hwnd, windowHidden},
	} {
		if p := classifyHWND(hwnd, tc.visible, tc.iconic, tc.fg, owner); p != tc.want {
			t.Fatal(tc, p)
		}
	}
}

func TestSnapshotCadenceSuspendsBothQueriesAndEmissions(t *testing.T) {
	now := time.Now()
	var s snapshotCadence
	v := windowView{phase: windowFocused, generation: 1, epoch: 1}
	step := func(after time.Duration, want bool) {
		t.Helper()
		got := s.due(v, "overview", now.Add(after))
		if got != want {
			t.Fatalf("t=%v phase=%v due=%v", after, v.phase, got)
		}
	}
	step(0, true)
	step(time.Second/2, false)
	step(time.Second, true)
	v.phase = windowUnfocused
	v.epoch++
	step(2*time.Second, false)
	step(3*time.Second, true)
	v.phase = windowFocused
	v.epoch++
	step(3100*time.Millisecond, true)
	step(3200*time.Millisecond, false)
	v.phase = windowMinimized
	v.epoch++
	step(time.Minute, false)
	v.phase = windowHidden
	v.epoch++
	step(time.Hour, false)
	v.phase = windowUnfocused
	v.epoch++
	step(time.Hour, true)
}

func TestRapidSecondMinimizeDefersNewEcoAndRejectsOldRestore(t *testing.T) {
	mem, clock := &fakeWindowMemory{}, &fakeWindowClock{}
	win := &fakeManagedWindow{state: windowFocused}
	c := newWindowController(false, false, clock.runtime(mem), func(_ uint64, close func() bool) managedWindow { win.onClose = close; return win })
	gen := c.snapshot().generation
	set := func(p windowPhase) { win.state = p; c.observe(gen) }
	set(windowMinimized)
	clock.pop(t, 1500*time.Millisecond)()
	set(windowFocused)
	set(windowMinimized)
	delayedRestore := clock.pop(t, 0)
	delayedRestore()
	if mem.enabled {
		t.Fatal("new minimize reused old Eco during its grace period")
	}
	clock.pop(t, 1500*time.Millisecond)()
	delayedRestore()
	if !mem.enabled {
		t.Fatal("old restore undid the later committed Eco")
	}
}
