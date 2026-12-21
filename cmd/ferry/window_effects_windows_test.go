//go:build windows

package main

import (
	"slices"
	"testing"
	"time"
)

type fakeWindowTimer struct {
	delay   time.Duration
	run     func()
	stopped bool
	fired   bool
}
type fakeWindowClock struct {
	timers   []*fakeWindowTimer
	reclaims int
}

func (f *fakeWindowClock) runtime(m *fakeWindowMemory) windowRuntime {
	return windowRuntime{after: func(d time.Duration, cb func()) func() bool {
		timer := &fakeWindowTimer{delay: d, run: cb}
		f.timers = append(f.timers, timer)
		return func() bool {
			if timer.stopped || timer.fired {
				return false
			}
			timer.stopped = true
			return true
		}
	}, memory: m, reclaim: func() { f.reclaims++ }}
}
func (f *fakeWindowClock) pop(t *testing.T, d time.Duration) func() {
	t.Helper()
	i := slices.IndexFunc(f.timers, func(task *fakeWindowTimer) bool { return task.delay == d })
	if i < 0 {
		t.Fatalf("missing timer %v in %+v", d, f.timers)
	}
	task := f.timers[i]
	fn := task.run
	task.fired = true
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
	baseReclaims := clock.reclaims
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
	if mem.trims != 1 || clock.reclaims != baseReclaims+1 {
		t.Fatal("startup trim/reclaim", mem.trims, clock.reclaims)
	}
	win.state = windowMinimized
	c.observe(next.generation)
	mem.onEnable = func() { win.state = windowFocused; c.observe(next.generation) }
	clock.pop(t, 1500*time.Millisecond)()
	if mem.enabled || mem.enables != 1 || mem.restores != 1 || clock.reclaims != baseReclaims+2 {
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
	if mem.trims != 2 || clock.reclaims != 2 {
		t.Fatal("idle trim/reclaim count", mem, clock.reclaims)
	}
	win.state = windowHidden
	clock.pop(t, 5*time.Minute)()
	if mem.trims != 2 || clock.reclaims != 2 || !c.IsSuspended() {
		t.Fatal("native hide did not suppress idle work")
	}
}

func TestHiddenWindowTrimsEnablesEcoAndRestoresOnShow(t *testing.T) {
	mem, clock := &fakeWindowMemory{}, &fakeWindowClock{}
	win := &fakeManagedWindow{state: windowFocused}
	c := newWindowController(false, false, clock.runtime(mem), func(_ uint64, close func() bool) managedWindow { win.onClose = close; return win })
	clock.pop(t, 0)()

	win.CloseWin()
	baseReclaims := clock.reclaims
	if !c.IsHidden() {
		t.Fatal("closing non-lightweight window should hide it")
	}
	trim := clock.pop(t, 1500*time.Millisecond)
	if mem.trims != 0 || mem.enables != 0 || clock.reclaims != baseReclaims {
		t.Fatal("hidden window was trimmed before delay", mem)
	}
	trim()
	if mem.trims != 1 || mem.enables != 1 || !mem.enabled || clock.reclaims != baseReclaims+1 {
		t.Fatal("hidden delay did not trim and enable EcoQoS", mem)
	}

	c.Show()
	clock.pop(t, 0)()
	if mem.enabled || mem.restores != 1 {
		t.Fatal("showing hidden window did not restore EcoQoS", mem)
	}
}

func TestShowingBeforeHiddenTrimCancelsStaleEffect(t *testing.T) {
	mem, clock := &fakeWindowMemory{}, &fakeWindowClock{}
	win := &fakeManagedWindow{state: windowFocused}
	c := newWindowController(false, false, clock.runtime(mem), func(_ uint64, close func() bool) managedWindow { win.onClose = close; return win })
	clock.pop(t, 0)()

	win.CloseWin()
	baseReclaims := clock.reclaims
	var pending *fakeWindowTimer
	for _, timer := range clock.timers {
		if timer.delay == 1500*time.Millisecond {
			pending = timer
			break
		}
	}
	if pending == nil {
		t.Fatal("hidden window did not schedule delayed trim")
	}
	c.Show()
	if !pending.stopped {
		t.Fatal("show did not cancel pending hidden trim")
	}
	clock.pop(t, 0)()
	pending.run()
	if mem.trims != 0 || mem.enables != 0 || mem.enabled || clock.reclaims != baseReclaims {
		t.Fatal("stale hidden trim ran after restore", mem)
	}
}

func TestLightweightDestroyInvalidatesPendingHiddenTrim(t *testing.T) {
	mem, clock := &fakeWindowMemory{}, &fakeWindowClock{}
	win := &fakeManagedWindow{state: windowFocused}
	c := newWindowController(false, false, clock.runtime(mem), func(_ uint64, close func() bool) managedWindow { win.onClose = close; return win })
	clock.pop(t, 0)()

	win.CloseWin()
	trim := clock.pop(t, 1500*time.Millisecond)
	c.SetLightweight(true)
	destroyReclaims := clock.reclaims
	trim()
	if win.closed != 1 || mem.trims != 0 || mem.enables != 0 || mem.enabled || clock.reclaims != destroyReclaims {
		t.Fatal("lightweight destruction allowed trim or EcoQoS on dead window", mem)
	}
}

func TestStartMinimizedHiddenTrimsAndLightweightDestroyRestoresEco(t *testing.T) {
	mem, clock := &fakeWindowMemory{}, &fakeWindowClock{}
	win := &fakeManagedWindow{state: windowHidden}
	c := newWindowController(true, false, clock.runtime(mem), func(_ uint64, close func() bool) managedWindow { win.onClose = close; return win })

	clock.pop(t, 1500*time.Millisecond)()
	if mem.trims != 1 || mem.enables != 1 || !mem.enabled || clock.reclaims != 1 {
		t.Fatal("start-minimized hidden window did not trim and enable EcoQoS", mem)
	}
	c.SetLightweight(true)
	clock.pop(t, 0)()
	if win.closed != 1 || mem.enabled || mem.restores != 1 {
		t.Fatal("destroying hidden window via lightweight mode did not restore EcoQoS", mem)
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
	clock.pop(t, 0)()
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
