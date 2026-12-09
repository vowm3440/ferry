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
