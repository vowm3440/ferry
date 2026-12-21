//go:build windows

package main

import (
	"context"
	"time"

	"ferry/internal/app"
	"ferry/internal/ipc"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type snapshotCadence struct {
	last     time.Time
	healthAt time.Time
	view     windowView
	page     string
	activity snapshotActivity
}

type snapshotActivity struct {
	connsActive bool
	logsActive  bool
}

func snapshotDemand(activity []snapshotActivity) snapshotActivity {
	if len(activity) > 0 {
		return activity[0]
	}
	return snapshotActivity{}
}

func sampleInterval(phase windowPhase, page string, activity ...snapshotActivity) time.Duration {
	demand := snapshotDemand(activity)
	if page != "" && page != "overview" && !demand.connsActive && !demand.logsActive {
		return 3 * time.Second
	}
	if phase == windowUnfocused && (page == "" || page == "overview") {
		return 2 * time.Second
	}
	return time.Second
}

func (s *snapshotCadence) due(v windowView, page string, now time.Time, activity ...snapshotActivity) bool {
	demand := snapshotDemand(activity)
	prev := s.view
	s.view = v
	if !v.phase.visible() {
		return false
	}
	force := !prev.phase.visible() || v.generation != prev.generation || v.phase == windowFocused && v.epoch != prev.epoch || page != s.page || demand != s.activity
	if !force && now.Sub(s.last) < sampleInterval(v.phase, page, demand) {
		return false
	}
	s.last, s.page, s.activity = now, page, demand
	return true
}

func (s *snapshotCadence) delay(v windowView, page string, activity ...snapshotActivity) time.Duration {
	// Reconcile HWND even if the framework lost a notification.
	if !v.phase.visible() {
		return time.Second
	}
	return min(time.Second, max(time.Millisecond, time.Until(s.last.Add(sampleInterval(v.phase, page, activity...)))))
}

type desktopSnapshots struct {
	core                  *app.Core
	session               *app.Session
	controller            *windowController
	refreshTray           func(context.Context)
	throttle              *trafficThrottle
	emit                  func(string, any)
	previous, healthState ipc.State
}

func emitSnapshots(ctx context.Context, desktop *application.App, core *app.Core, session *app.Session, win *windowController, tray *trayController, throttle *trafficThrottle) {
	d := desktopSnapshots{core: core, session: session, controller: win, throttle: throttle, refreshTray: tray.Refresh, emit: func(name string, data any) { desktop.Event.Emit(name, data) }}
	var cadence snapshotCadence
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-win.wake:
		case <-timer.C:
		}
		timer.Reset(d.step(ctx, &cadence, time.Now()))
	}
}

func (d *desktopSnapshots) step(ctx context.Context, cadence *snapshotCadence, now time.Time) time.Duration {
	v := d.controller.snapshot()
	page := d.session.ActivePage()
	activity := d.throttle.Activity()
	old := cadence.view
	windowChanged := v.generation != old.generation
	focusChanged := v.epoch != old.epoch && (v.phase == windowFocused || !old.phase.visible())
	activityChanged := activity != cadence.activity
	if v.phase.visible() && (windowChanged || focusChanged || activityChanged) {
		d.throttle.ForceNext()
	}
	if cadence.due(v, page, now, activity) {
		cadence.healthAt = now
		state := d.health(ctx)
		d.poll(ctx, v, page, state)
	} else if !v.phase.visible() && (cadence.healthAt.IsZero() || now.Sub(cadence.healthAt) >= 5*time.Second) {
		cadence.healthAt = now
		d.health(ctx)
	}
	return cadence.delay(v, page, activity)
}

func (d *desktopSnapshots) health(ctx context.Context) ipc.State {
	state := pollCoreState(ctx, d.core, d.session)
	prev := d.healthState
	if prev.Status != state.Status || prev.CoreInstanceID != state.CoreInstanceID || prev.RestartCount != state.RestartCount {
		d.session.InvalidateConnectionStream()
	}
	if stateChanged(state, prev) && d.refreshTray != nil {
		d.refreshTray(ctx)
	}
	d.healthState = state
	return state
}

func (d *desktopSnapshots) poll(parent context.Context, v windowView, page string, state ipc.State) {
	ctx, cancel := context.WithCancel(v.ctx)
	stop := context.AfterFunc(parent, cancel)
	defer func() { stop(); cancel() }()
	current := func() bool { return ctx.Err() == nil && d.controller.valid(v) }
	if !current() {
		return
	}
	prev := d.previous
	if prev.Status == "running" && state.Status != "running" {
		stopCtx, done := context.WithTimeout(ctx, 2*time.Second)
		d.session.ResetTelemetryOnStop(stopCtx)
		done()
	}
	if stateChanged(state, prev) {
		if !d.controller.publish(v, func() { d.emit("core:state", state) }) {
			return
		}
	}
	d.previous = state
	if !current() {
		return
	}
	if state.Status != "running" {
		return
	}
	pollCtx, done := context.WithTimeout(ctx, 2*time.Second)
	defer done()
	if traffic, err := d.core.Snapshot(pollCtx); err == nil && current() && d.session.ActivePage() == page {
		d.controller.publish(v, func() {
			if payload, ok := d.throttle.Decide(page, traffic, time.Now()); ok {
				d.emit("traffic", payload)
			}
		})
	}
	if current() {
		d.session.PollTelemetry(pollCtx)
	}
}
