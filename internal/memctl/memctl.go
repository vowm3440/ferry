// Package memctl configures soft Go runtime memory bounds and performs safe
// OS page/working-set reclamation for both Ferry GUI and ferry-core processes.
// It intentionally imports zero sing-box packages.
package memctl

import (
	"context"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"time"
)

const (
	coreGCPercent   = 35
	coreMemoryLimit = 16 << 20 // 16 MiB soft Go target (bursts do not OOM; scavenged post-spike)
	guiGCPercent    = 40
	guiMemoryLimit  = 14 << 20 // 14 MiB soft Go target
)

var guiReclaimer = reclaimer{trim: trimProcessWorkingSet}

type reclaimer struct {
	pending atomic.Bool
	trim    func()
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
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.reclaim()
		}
	}
}
