//go:build windows

package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"ferry/internal/app"
	"ferry/internal/ipc"
)

type sampleRemote struct {
	state           ipc.State
	status, traffic int
	duringSnapshot  func()
}

func (r *sampleRemote) Status(context.Context) (ipc.State, error) { r.status++; return r.state, nil }
func (r *sampleRemote) Snapshot(context.Context) (ipc.Traffic, error) {
	r.traffic++
	if r.duringSnapshot != nil {
		r.duringSnapshot()
	}
	return ipc.Traffic{Up: 128}, nil
}
func (r *sampleRemote) Start(context.Context, json.RawMessage) error     { return nil }
func (r *sampleRemote) Stop(context.Context) error                       { return nil }
func (r *sampleRemote) SetMode(context.Context, string) error            { return nil }
func (r *sampleRemote) SelectNode(context.Context, string, string) error { return nil }

func TestSampleIntervalUsesIdlePageAndDemandCadence(t *testing.T) {
	for _, tc := range []struct {
		phase    windowPhase
		page     string
		activity snapshotActivity
		want     time.Duration
	}{
		{windowFocused, "overview", snapshotActivity{}, time.Second},
		{windowUnfocused, "overview", snapshotActivity{}, 2 * time.Second},
		{windowFocused, "nodes", snapshotActivity{}, 3 * time.Second},
		{windowFocused, "conns", snapshotActivity{}, 3 * time.Second},
		{windowFocused, "conns", snapshotActivity{connsActive: true}, time.Second},
		{windowFocused, "logs", snapshotActivity{logsActive: true}, time.Second},
		{windowFocused, "logs", snapshotActivity{}, 3 * time.Second},
	} {
		if got := sampleInterval(tc.phase, tc.page, tc.activity); got != tc.want {
			t.Fatalf("sampleInterval(%v, %q, %+v) = %v, want %v", tc.phase, tc.page, tc.activity, got, tc.want)
		}
	}
}

func TestSnapshotCadenceResetsForDemandPageAndRefocus(t *testing.T) {
	var cadence snapshotCadence
	v := windowView{phase: windowFocused, generation: 1, epoch: 1}
	start := time.Unix(1234, 0)
	inactive := snapshotActivity{}
	active := snapshotActivity{connsActive: true}
	if !cadence.due(v, "nodes", start, inactive) || cadence.due(v, "nodes", start.Add(2*time.Second), inactive) {
		t.Fatal("inactive non-overview cadence should wait three seconds")
	}
	if !cadence.due(v, "nodes", start.Add(2100*time.Millisecond), active) {
		t.Fatal("activating a demand should force an immediate sample")
	}
	if !cadence.due(v, "overview", start.Add(2200*time.Millisecond), inactive) {
		t.Fatal("switching to overview should force an immediate sample")
	}
	v.phase, v.epoch = windowUnfocused, v.epoch+1
	if cadence.due(v, "overview", start.Add(2300*time.Millisecond), inactive) {
		t.Fatal("blur alone should retain the overview unfocused cadence")
	}
	v.phase, v.epoch = windowFocused, v.epoch+1
	if !cadence.due(v, "overview", start.Add(2400*time.Millisecond), inactive) {
		t.Fatal("refocusing should force an immediate sample")
	}
}

func TestDesktopPollingHiddenMaintenanceAndSameStatusCoreReplacement(t *testing.T) {
	r := &sampleRemote{state: ipc.State{Status: "running", CoreInstanceID: "first"}}
	s := app.NewSession(r)
	core, _, _ := s.Services()
	win := &fakeManagedWindow{state: windowFocused}
	rt := (&fakeWindowClock{}).runtime(&fakeWindowMemory{})
	c := newWindowController(false, false, rt, func(_ uint64, _ func() bool) managedWindow { return win })
	events := map[string]int{}
	tray := 0
	d := desktopSnapshots{core: core, session: s, throttle: newTrafficThrottle(), controller: c, refreshTray: func(context.Context) { tray++ }, emit: func(name string, _ any) { events[name]++ }}
	var cadence snapshotCadence
	start := time.Unix(1234, 0)
	step := func(sec int) { d.step(context.Background(), &cadence, start.Add(time.Duration(sec)*time.Second)) }
	step(0)
	win.state = windowUnfocused
	step(1)
	step(2)
	if r.traffic != 2 || events["traffic"] != 2 || events["core:state"] != 1 {
		t.Fatal(r, events)
	}
	win.state = windowMinimized
	step(3)
	r.state.CoreInstanceID = "second"
	r.state.RestartCount++
	step(7)
	step(12)
	if r.status != 4 || r.traffic != 2 || events["core:state"] != 1 || tray != 2 {
		t.Fatal("hidden health/telemetry", r, events, tray)
	}
	win.state = windowFocused
	step(13)
	if events["core:state"] != 2 || r.traffic != 3 {
		t.Fatal("running→running replacement lost on resume", r, events)
	}
	r.duringSnapshot = func() { win.state = windowHidden; c.snapshot() }
	step(14)
	if events["traffic"] != 3 {
		t.Fatal("late traffic reached hidden document", events)
	}
}

func TestDesktopPollingBacksOffIdlePageAndWakesOnOverviewOrFocus(t *testing.T) {
	r := &sampleRemote{state: ipc.State{Status: "running"}}
	s := app.NewSession(r)
	s.SetViewState("nodes", false, false)
	throttle := newTrafficThrottle()
	s.SetViewStateHook(func(_ string, connsActive, logsActive bool) {
		throttle.SetActivity(snapshotActivity{connsActive: connsActive, logsActive: logsActive})
	})
	core, _, _ := s.Services()
	win := &fakeManagedWindow{state: windowFocused}
	rt := (&fakeWindowClock{}).runtime(&fakeWindowMemory{})
	c := newWindowController(false, false, rt, func(_ uint64, _ func() bool) managedWindow { return win })
	events := map[string]int{}
	d := desktopSnapshots{core: core, session: s, throttle: throttle, controller: c, emit: func(name string, _ any) { events[name]++ }}
	var cadence snapshotCadence
	start := time.Unix(1234, 0)
	step := func(after time.Duration) { d.step(context.Background(), &cadence, start.Add(after)) }
	step(0)
	step(time.Second)
	step(2 * time.Second)
	if r.traffic != 1 {
		t.Fatalf("idle non-overview page sampled too frequently: %d", r.traffic)
	}
	step(3 * time.Second)
	if r.traffic != 2 {
		t.Fatalf("idle non-overview page did not sample at three seconds: %d", r.traffic)
	}
	s.SetViewState("overview", false, false)
	step(3100 * time.Millisecond)
	if r.traffic != 3 {
		t.Fatalf("overview switch did not sample immediately: %d", r.traffic)
	}
	win.state = windowUnfocused
	step(3200 * time.Millisecond)
	win.state = windowFocused
	step(3300 * time.Millisecond)
	if r.traffic != 4 {
		t.Fatalf("refocus did not sample immediately: %d", r.traffic)
	}
	s.SetViewState("conns", true, false)
	step(3400 * time.Millisecond)
	if r.traffic != 5 {
		t.Fatalf("activating connections did not sample immediately: %d", r.traffic)
	}
	step(4400 * time.Millisecond)
	if r.traffic != 6 {
		t.Fatalf("active connections page did not retain the one-second cadence: %d", r.traffic)
	}
}
