package memctl

import (
	"context"
	"runtime"
	"runtime/debug"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemctlConfigureReclaimAndTrimmerLifecycle(t *testing.T) {
	ConfigureCore()
	buf := make([]byte, 4<<20)
	buf[0] = 1
	_ = buf
	trimmed := make(chan struct{}, 8)
	r := reclaimer{trim: func() { trimmed <- struct{}{} }}
	r.reclaim()

	ConfigureGUI()
	r.later(time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.periodic(ctx, 20*time.Millisecond)
		close(done)
	}()
	time.Sleep(35 * time.Millisecond)
	cancel()
	select {
	case <-done:
		if len(trimmed) != 1 {
			t.Fatalf("unstable idle state reclaimed memory: trims=%d", len(trimmed))
		}
	case <-time.After(time.Second):
		t.Fatal("StartBackgroundTrimmer did not exit promptly on context cancel")
	}
}

func TestAsyncReclaimDoesNotSeedStableIdle(t *testing.T) {
	r := reclaimer{trim: func() {}}
	r.later(0)
	deadline := time.Now().Add(time.Second)
	for r.pending.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if r.pending.Load() {
		t.Fatal("asynchronous reclaim did not finish its idle check")
	}

	active, ready := r.activitySampleAt(time.Now().Add(defaultTrimInterval), 20*time.Millisecond)
	if active || ready {
		t.Fatalf("asynchronous check seeded stable idle: active=%t ready=%t", active, ready)
	}
}

func TestDelayedReclaimRemainsCoalescedUntilWorkCompletes(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	second := make(chan struct{}, 1)
	defer close(release)
	var trims atomic.Int32
	r := reclaimer{idleSamples: 2, idleSince: time.Now().Add(-defaultTrimInterval), trim: func() {
		if trims.Add(1) == 1 {
			close(entered)
			<-release
		} else {
			second <- struct{}{}
		}
	}}
	r.later(time.Millisecond)
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("first reclamation did not start")
	}
	r.later(time.Millisecond)
	select {
	case <-second:
		t.Fatal("duplicate reclamation started before the first completed")
	case <-time.After(40 * time.Millisecond):
	}
	if got := trims.Load(); got != 1 {
		t.Fatalf("overlapping reclamations started: %d", got)
	}
}

func TestPeriodicTrimmerAdaptsToActivity(t *testing.T) {
	var active atomic.Bool
	active.Store(true)
	checks := make(chan bool, 4)
	trimmed := make(chan struct{}, 2)
	r := reclaimer{
		active: func() bool {
			value := active.Load()
			checks <- value
			return value
		},
		trim: func() { trimmed <- struct{}{} },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.periodic(ctx, 40*time.Millisecond)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	if got := <-checks; !got {
		t.Fatal("first trimmer check should observe activity")
	}
	select {
	case <-checks:
		t.Fatal("active trimmer did not back off its next check")
	case <-trimmed:
		t.Fatal("trimmer reclaimed during activity")
	case <-time.After(60 * time.Millisecond):
	}
	active.Store(false)
	select {
	case got := <-checks:
		if got {
			t.Fatal("trimmer missed the transition to idle")
		}
	case <-time.After(time.Second):
		t.Fatal("trimmer did not recheck after backing off")
	}
	select {
	case <-trimmed:
		t.Fatal("one idle sample reclaimed memory before stable idle")
	case <-time.After(20 * time.Millisecond):
	}
	select {
	case got := <-checks:
		if got {
			t.Fatal("trimmer did not remain idle for the confirmation sample")
		}
	case <-time.After(time.Second):
		t.Fatal("trimmer did not take its second idle sample")
	}
	select {
	case <-trimmed:
	case <-time.After(time.Second):
		t.Fatal("stable idle trimmer did not reclaim")
	}
	active.Store(true)
	select {
	case got := <-checks:
		if !got {
			t.Fatal("trimmer did not resume activity checks")
		}
	case <-time.After(80 * time.Millisecond):
		t.Fatal("trimmer did not reset cadence after idle")
	}
}

func TestAllocationActivityUsesPerSampleThreshold(t *testing.T) {
	values := []uint64{100, 100 + activeAllocThreshold - 1, 100 + 2*activeAllocThreshold - 1, 100 + 3*activeAllocThreshold - 1}
	index := 0
	check, _ := allocationActivityCheck(func() uint64 {
		value := values[index]
		if index < len(values)-1 {
			index++
		}
		return value
	})
	if check() {
		t.Fatal("below-threshold allocation was marked active")
	}
	if !check() {
		t.Fatal("threshold-sized allocation was not marked active")
	}
	if !check() {
		t.Fatal("large allocation after an active sample was not marked active")
	}
	if check() {
		t.Fatal("unchanged allocation was marked active")
	}
}

func TestPeriodicTrimmerIgnoresStartupAndReclaimAllocations(t *testing.T) {
	var allocated atomic.Uint64
	active, reset := allocationActivityCheck(allocated.Load)
	allocated.Add(activeAllocThreshold)
	trimmed := make(chan struct{}, 2)
	r := reclaimer{
		active:        active,
		resetActivity: reset,
		trim: func() {
			allocated.Add(activeAllocThreshold)
			trimmed <- struct{}{}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.periodic(ctx, 20*time.Millisecond)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	for range 2 {
		select {
		case <-trimmed:
		case <-time.After(200 * time.Millisecond):
			t.Fatal("startup or reclaim allocations delayed an idle reclamation")
		}
	}
}

type testActivitySource struct {
	connections int
	upload      int64
	download    int64
}

func (s *testActivitySource) ConnectionsLen() int   { return s.connections }
func (s *testActivitySource) Total() (int64, int64) { return s.upload, s.download }

func TestTrafficActivityUsesConnectionsAndCounterDeltas(t *testing.T) {
	source := &testActivitySource{upload: 100, download: 200}
	r := reclaimer{}
	r.setActivitySource(source)
	if r.isActive() {
		t.Fatal("unchanged idle traffic was marked active")
	}
	source.upload += 5
	if !r.isActive() {
		t.Fatal("traffic counter delta was not marked active")
	}
	if r.isActive() {
		t.Fatal("unchanged counters were repeatedly marked active")
	}
	source.connections = 1
	if !r.isActive() {
		t.Fatal("active connection was not marked active")
	}
}

func TestActivityRequiresAStableQuietInterval(t *testing.T) {
	r := reclaimer{activity: &testActivitySource{}, hasCounters: true}
	start := time.Unix(1000, 0)
	if active, ready := r.activitySampleAt(start, time.Second); active || ready {
		t.Fatal("first quiet sample was treated as stable")
	}
	if active, ready := r.activitySampleAt(start.Add(100*time.Millisecond), time.Second); active || ready {
		t.Fatal("closely spaced quiet samples triggered reclamation")
	}
	if active, ready := r.activitySampleAt(start.Add(time.Second), time.Second); active || !ready {
		t.Fatal("quiet interval did not become stable after its full duration")
	}
	source := r.activity.(*testActivitySource)
	source.connections = 1
	if active, ready := r.activitySampleAt(start.Add(2*time.Second), time.Second); !active || ready {
		t.Fatal("activity did not reset the stable-idle interval")
	}
}

func TestAdaptiveMemoryPolicyAddsActiveHeadroomAndDecaysAboveLiveHeap(t *testing.T) {
	policy := memoryPolicy{idleGCPercent: 35, activeGCPercent: activeGCPercent, idleLimit: 16 << 20, minHeadroom: 8 << 20, activeHeadroom: activeHeapHeadroom, decayStep: 4 << 20}
	idleGC, idleLimit := policy.next(12<<20, 0, false)
	activeGC, activeLimit := policy.next(12<<20, idleLimit, true)
	if idleGC != 35 || activeGC != 100 || activeLimit < 80<<20 {
		t.Fatalf("policy transition idle=(%d,%d) active=(%d,%d)", idleGC, idleLimit, activeGC, activeLimit)
	}
	nextGC, nextLimit := policy.next(12<<20, activeLimit, false)
	if nextGC != idleGC || nextLimit >= activeLimit || nextLimit < (12<<20)+policy.minHeadroom {
		t.Fatalf("idle policy did not decay safely: gc=%d limit=%d activeLimit=%d", nextGC, nextLimit, activeLimit)
	}
	_, liveFloor := policy.next(40<<20, 0, false)
	if liveFloor < (40<<20)+policy.minHeadroom {
		t.Fatalf("soft limit %d fell below live heap plus headroom", liveFloor)
	}
}

func TestActivitySourceImmediatelyAppliesActiveMemoryPolicy(t *testing.T) {
	oldGC := debug.SetGCPercent(-1)
	oldLimit := debug.SetMemoryLimit(-1)
	defer debug.SetGCPercent(oldGC)
	defer debug.SetMemoryLimit(oldLimit)

	r := reclaimer{policy: memoryPolicy{
		idleGCPercent: 35, activeGCPercent: activeGCPercent, idleLimit: 16 << 20,
		minHeadroom: 8 << 20, activeHeadroom: activeHeapHeadroom, decayStep: 4 << 20,
	}}
	r.configured.Store(true)
	r.applyMemoryPolicy(false)
	r.setActivitySource(&testActivitySource{connections: 1})
	gotGC := debug.SetGCPercent(-1)
	debug.SetGCPercent(gotGC)
	if gotGC != 100 || r.memoryLimit < 80<<20 {
		t.Fatalf("active policy was not applied on attach: gc=%d limit=%d", gotGC, r.memoryLimit)
	}
}

func TestIdlePolicyDecaysAfterStableFakeClockSamples(t *testing.T) {
	r := reclaimer{activity: &testActivitySource{}, hasCounters: true}
	start := time.Unix(2000, 0)
	if active, ready := r.activitySampleAt(start, 2*time.Second); active || ready {
		t.Fatal("first quiet sample was treated as stable")
	}
	if active, ready := r.activitySampleAt(start.Add(time.Second), 2*time.Second); active || ready {
		t.Fatal("idle policy decayed before the quiet interval elapsed")
	}
	if active, ready := r.activitySampleAt(start.Add(2*time.Second), 2*time.Second); active || !ready {
		t.Fatal("fake clock did not confirm stable idle")
	}
	gc, limit := (memoryPolicy{idleGCPercent: 35, activeGCPercent: activeGCPercent, idleLimit: 16 << 20, minHeadroom: 8 << 20, activeHeadroom: activeHeapHeadroom, decayStep: 4 << 20}).next(12<<20, 80<<20, false)
	if gc != 35 || limit != 76<<20 {
		t.Fatalf("stable-idle decay got gc=%d limit=%d, want gc=35 limit=%d", gc, limit, 76<<20)
	}
}

func TestReclaimUsesOneGarbageCollection(t *testing.T) {
	oldGC := debug.SetGCPercent(-1)
	defer debug.SetGCPercent(oldGC)
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	r := reclaimer{trim: func() {}}
	r.reclaim()
	runtime.ReadMemStats(&after)
	if got := after.NumGC - before.NumGC; got != 1 {
		t.Fatalf("reclaim triggered %d garbage collections, want 1", got)
	}
}

func TestActiveMemorySkipsAsyncReclamation(t *testing.T) {
	var active atomic.Bool
	active.Store(true)
	var trims atomic.Int32
	r := reclaimer{active: active.Load, trim: func() { trims.Add(1) }}
	r.later(time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if trims.Load() != 0 {
		t.Fatalf("active async request trimmed working set %d times", trims.Load())
	}
}
