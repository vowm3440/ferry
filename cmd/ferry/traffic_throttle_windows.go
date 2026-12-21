//go:build windows

package main

import (
	"sync"
	"time"

	"ferry/internal/ipc"
)

type trafficThrottle struct {
	mu                               sync.Mutex
	forceNext                        bool
	lastPage                         string
	lastActiveConns, lastMemoryBytes int64
	lastEmit                         time.Time
	idle                             bool
	activity                         snapshotActivity
}

func newTrafficThrottle() *trafficThrottle { return &trafficThrottle{forceNext: true} }
func (t *trafficThrottle) ForceNext()      { t.mu.Lock(); t.forceNext = true; t.mu.Unlock() }

func (t *trafficThrottle) SetActivity(activity snapshotActivity) {
	t.mu.Lock()
	t.activity = activity
	t.mu.Unlock()
}

func (t *trafficThrottle) Activity() snapshotActivity {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.activity
}

// Keep wall-clock heartbeat and summary intervals independent of the underlying sample rate.
func (t *trafficThrottle) Decide(page string, raw ipc.Traffic, now time.Time) (ipc.Traffic, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if page == "" {
		page = "overview"
	}
	force := t.forceNext || page != t.lastPage
	t.forceNext = false
	t.lastPage = page
	connsChanged := raw.ActiveConns != t.lastActiveConns
	interval := now.Sub(t.lastEmit)
	if page == "overview" {
		idle := raw.Up == 0 && raw.Down == 0 && allZeroSlice(raw.UpHistory) && allZeroSlice(raw.DownHistory)
		if idle && t.idle && !force && !connsChanged && interval < 10*time.Second {
			return ipc.Traffic{}, false
		}
		t.idle = idle
	} else {
		t.idle = false
		delta := raw.MemoryBytes - t.lastMemoryBytes
		if !force && !connsChanged && delta < 256<<10 && delta > -(256<<10) && interval < 3*time.Second {
			return ipc.Traffic{}, false
		}
		raw.Summary = true
		raw.UpHistory, raw.DownHistory, raw.TopApps = nil, nil, nil
	}
	t.lastActiveConns, t.lastMemoryBytes = raw.ActiveConns, raw.MemoryBytes
	t.lastEmit = now
	return raw, true
}

func allZeroSlice(values []int64) bool {
	for _, v := range values {
		if v != 0 {
			return false
		}
	}
	return true
}
