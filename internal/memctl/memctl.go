// Package memctl configures soft Go runtime memory bounds and performs safe
// OS page/working-set reclamation for both Ferry GUI and ferry-core processes.
// It intentionally imports zero sing-box packages.
package memctl

import (
	"context"
	"runtime/debug"
	"runtime/metrics"
	"sync"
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
	activeGCPercent      = 100
	minimumHeapHeadroom  = 8 << 20
	activeHeapHeadroom   = 64 << 20
	heapLimitDecayStep   = 4 << 20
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
	activityMu    sync.Mutex
	activity      ActivitySource
	idleSamples   uint8
	idleSince     time.Time
	previousUp    int64
	previousDown  int64
	hasCounters   bool
	runtimeActive bool
	policyMu      sync.Mutex
	policy        memoryPolicy
	configured    atomic.Bool
	memoryLimit   uint64
}

type ActivitySource interface {
	ConnectionsLen() int
	Total() (int64, int64)
}

type memoryPolicy struct {
	idleGCPercent   int
	activeGCPercent int
	idleLimit       uint64
	minHeadroom     uint64
	activeHeadroom  uint64
	decayStep       uint64
}

// ConfigureCore sets aggressive GC pacing and a soft memory target for ferry-core.
func ConfigureCore() {
	guiReclaimer.setRuntimeActivity(false)
	guiReclaimer.configurePolicy(memoryPolicy{
		idleGCPercent: coreGCPercent, activeGCPercent: activeGCPercent,
		idleLimit: coreMemoryLimit, minHeadroom: minimumHeapHeadroom,
		activeHeadroom: activeHeapHeadroom, decayStep: heapLimitDecayStep,
	})
}

// ConfigureGUI sets compact GC pacing and a soft memory target for Ferry GUI.
func ConfigureGUI() {
	guiReclaimer.setRuntimeActivity(true)
	guiReclaimer.configurePolicy(memoryPolicy{
		idleGCPercent: guiGCPercent, activeGCPercent: activeGCPercent,
		idleLimit: guiMemoryLimit, minHeadroom: minimumHeapHeadroom,
		activeHeadroom: activeHeapHeadroom, decayStep: heapLimitDecayStep,
	})
}

// SetActivitySource connects the core traffic manager without importing core types.
func SetActivitySource(source ActivitySource) { guiReclaimer.setActivitySource(source) }

// Reclaim forces garbage collection, releases idle Go heap spans to the OS,
// and trims cold pages from the process working set.
func Reclaim() {
	guiReclaimer.reclaim()
}

func (r *reclaimer) reclaim() {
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
		defer r.pending.Store(false)
		time.Sleep(settle)
		active, ready := r.activityCheckAt(time.Now(), defaultTrimInterval, false)
		if active {
			r.applyMemoryPolicy(true)
		} else if ready {
			r.reclaim()
			r.applyMemoryPolicy(false)
		}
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
			active, ready := r.activitySampleAt(time.Now(), interval)
			if active {
				r.applyMemoryPolicy(true)
				wait = nextTrimInterval(wait, maxInterval)
			} else {
				if ready {
					r.reclaim()
					r.applyMemoryPolicy(false)
					if r.resetActivity != nil {
						r.resetActivity()
					}
				}
				wait = interval
			}
			timer.Reset(wait)
		}
	}
}

func (r *reclaimer) setActivitySource(source ActivitySource) {
	r.activityMu.Lock()
	r.activity = source
	r.hasCounters = source != nil
	r.idleSamples = 0
	r.idleSince = time.Time{}
	if source != nil {
		r.previousUp, r.previousDown = source.Total()
	}
	r.activityMu.Unlock()
	if source != nil {
		r.applyMemoryPolicy(true)
	}
}

func (r *reclaimer) setRuntimeActivity(enabled bool) {
	r.activityMu.Lock()
	r.runtimeActive = enabled
	r.activityMu.Unlock()
}

func (r *reclaimer) isActive() bool {
	active, _ := r.activitySampleAt(time.Now(), defaultTrimInterval)
	return active
}

func (r *reclaimer) activitySampleAt(now time.Time, minimumQuiet time.Duration) (bool, bool) {
	return r.activityCheckAt(now, minimumQuiet, true)
}

func (r *reclaimer) activityCheckAt(now time.Time, minimumQuiet time.Duration, recordIdle bool) (bool, bool) {
	r.activityMu.Lock()
	defer r.activityMu.Unlock()
	if r.activeLocked() {
		r.idleSamples = 0
		r.idleSince = time.Time{}
		return true, false
	}
	if !recordIdle {
		return false, r.idleSamples >= 2 && now.Sub(r.idleSince) >= minimumQuiet
	}
	if r.idleSamples == 0 {
		r.idleSince = now
	}
	if r.idleSamples < 2 {
		r.idleSamples++
	}
	return false, r.idleSamples >= 2 && now.Sub(r.idleSince) >= minimumQuiet
}

func (r *reclaimer) activeLocked() bool {
	if source := r.activity; source != nil {
		upload, download := source.Total()
		active := source.ConnectionsLen() > 0 || (r.hasCounters && (upload != r.previousUp || download != r.previousDown))
		r.previousUp, r.previousDown, r.hasCounters = upload, download, true
		return active
	}
	active, enabled := r.active, r.runtimeActive || !r.configured.Load()
	return enabled && active != nil && active()
}

func (r *reclaimer) configurePolicy(policy memoryPolicy) {
	r.policyMu.Lock()
	r.policy = policy
	r.configured.Store(true)
	r.policyMu.Unlock()
	r.applyMemoryPolicy(false)
}

func (r *reclaimer) applyMemoryPolicy(active bool) {
	r.policyMu.Lock()
	defer r.policyMu.Unlock()
	if !r.configured.Load() {
		return
	}
	gcPercent, limit := r.policy.next(heapObjectsBytes(), r.memoryLimit, active)
	r.memoryLimit = limit
	debug.SetGCPercent(gcPercent)
	debug.SetMemoryLimit(int64(limit))
}

func heapObjectsBytes() uint64 {
	values := [1]metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(values[:])
	return values[0].Value.Uint64()
}

func (policy memoryPolicy) next(heapAlloc, previous uint64, active bool) (int, uint64) {
	idleFloor := max(policy.idleLimit, heapAlloc+policy.minHeadroom)
	if active {
		activeLimit := max(policy.idleLimit+policy.activeHeadroom, heapAlloc+policy.activeHeadroom)
		return policy.activeGCPercent, max(activeLimit, previous)
	}
	if previous > idleFloor {
		return policy.idleGCPercent, max(idleFloor, previous-min(policy.decayStep, previous-idleFloor))
	}
	return policy.idleGCPercent, idleFloor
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
	var mu sync.Mutex
	previous := read()
	check := func() bool {
		mu.Lock()
		defer mu.Unlock()
		current := read()
		active := current >= previous && current-previous >= activeAllocThreshold
		previous = current
		return active
	}
	reset := func() {
		mu.Lock()
		previous = read()
		mu.Unlock()
	}
	return check, reset
}
