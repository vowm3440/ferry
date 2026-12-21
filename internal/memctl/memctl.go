// Package memctl configures soft Go runtime memory bounds and performs safe
// OS page/working-set reclamation for both Ferry GUI and ferry-core processes.
// It intentionally imports zero sing-box packages.
package memctl

import (
	"context"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync/atomic"
	"time"
)

const (
	coreGCPercent        = 35
	coreMemoryLimit      = 16 << 20 // 16 MiB soft Go target (bursts do not OOM; scavenged post-spike)
	guiGCPercent         = 40
	guiMemoryLimit       = 14 << 20 // 14 MiB soft Go target
	defaultTrimInterval  = 30 * time.Second
	maxTrimInterval      = 5 * time.Minute
	activeAllocThreshold = 512 << 10
)

var guiReclaimer = func() reclaimer {
	active, reset := runtimeActivityCheck()
	return reclaimer{trim: trimProcessWorkingSet, active: active, resetActivity: reset}
}()

type reclaimer struct {
	pending       atomic.Bool
	trim          func()
	active        func() bool
	resetActivity func()
}

// ConfigureCore sets aggressive GC pacing and a soft memory target for ferry-core.
func ConfigureCore() {
	debug.SetGCPercent(coreGCPercent)
	debug.SetMemoryLimit(coreMemoryLimit)
}

// ConfigureGUI sets compact GC pacing and a soft memory target for Ferry GUI.
func ConfigureGUI() {
	debug.SetGCPercent(guiGCPercent)
	debug.SetMemoryLimit(guiMemoryLimit)
}

// Reclaim forces garbage collection, releases idle Go heap spans to the OS,
// and trims cold pages from the process working set.
func Reclaim() {
	guiReclaimer.reclaim()
}

func (r *reclaimer) reclaim() {
	runtime.GC()
	debug.FreeOSMemory()
	r.trim()
}

// ReclaimAsync schedules a coalesced background memory reclamation after a
// brief settle delay so rapid config transitions only reclaim once.
func ReclaimAsync() {
	guiReclaimer.later(180 * time.Millisecond)
}

func (r *reclaimer) later(settle time.Duration) {
	if !r.pending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		time.Sleep(settle)
		r.pending.Store(false)
		r.reclaim()
	}()
}

// StartBackgroundTrimmer periodically reclaims idle heap and cold working-set pages.
func StartBackgroundTrimmer(ctx context.Context, interval time.Duration) {
	guiReclaimer.periodic(ctx, interval)
}

func (r *reclaimer) periodic(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = defaultTrimInterval
	}
	maxInterval := maxTrimInterval
	if interval > maxInterval {
		maxInterval = interval
	}
	wait := interval
	timer := time.NewTimer(wait)
	defer timer.Stop()
	if r.resetActivity != nil {
		r.resetActivity()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
			if r.active != nil && r.active() {
				wait = nextTrimInterval(wait, maxInterval)
			} else {
				r.reclaim()
				if r.resetActivity != nil {
					r.resetActivity()
				}
				wait = interval
			}
			timer.Reset(wait)
		}
	}
}

func nextTrimInterval(current, maximum time.Duration) time.Duration {
	if current >= maximum || current > maximum/2 {
		return maximum
	}
	return current * 2
}

func runtimeActivityCheck() (func() bool, func()) {
	return allocationActivityCheck(func() uint64 {
		values := [1]metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
		metrics.Read(values[:])
		return values[0].Value.Uint64()
	})
}

func allocationActivityCheck(read func() uint64) (func() bool, func()) {
	previous := read()
	check := func() bool {
		current := read()
		active := current >= previous && current-previous >= activeAllocThreshold
		previous = current
		return active
	}
	reset := func() { previous = read() }
	return check, reset
}
