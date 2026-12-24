package rulesets

import (
	"reflect"
	"time"

	"github.com/sagernet/sing-box/option"
)

const decodedSRSIdleTTL = 5 * time.Minute

// DecodedSize conservatively accounts for Go structures and their backing
// storage, including opaque immutable domain matchers and IP sets. The margin
// covers allocator classes, maps and compiled matcher overhead.
func DecodedSize(rules option.PlainRuleSet) uint64 {
	value := reflect.ValueOf(rules)
	return 2 * (uint64(value.Type().Size()) + backingSize(value, make(map[uintptr]bool)))
}

func backingSize(value reflect.Value, seen map[uintptr]bool) uint64 {
	var size uint64
	switch value.Kind() {
	case reflect.String:
		return uint64(value.Len())
	case reflect.Interface:
		if !value.IsNil() {
			return uint64(value.Elem().Type().Size()) + backingSize(value.Elem(), seen)
		}
	case reflect.Pointer:
		if !value.IsNil() && !seen[value.Pointer()] {
			seen[value.Pointer()] = true
			return uint64(value.Elem().Type().Size()) + backingSize(value.Elem(), seen)
		}
	case reflect.Slice:
		size = uint64(value.Cap()) * uint64(value.Type().Elem().Size())
		for i := 0; i < value.Len(); i++ {
			size += backingSize(value.Index(i), seen)
		}
	case reflect.Array:
		for i := 0; i < value.Len(); i++ {
			size += backingSize(value.Index(i), seen)
		}
	case reflect.Struct:
		for i := 0; i < value.NumField(); i++ {
			size += backingSize(value.Field(i), seen)
		}
	case reflect.Map:
		if !value.IsNil() {
			size = 64 + uint64(value.Len())*(32+uint64(value.Type().Key().Size()+value.Type().Elem().Size()))
			iter := value.MapRange()
			for iter.Next() {
				size += backingSize(iter.Key(), seen) + backingSize(iter.Value(), seen)
			}
		}
	}
	return size
}

func (m *Manager) pruneSnapshotsLocked(now time.Time) {
	for id, snapshot := range m.snapshotCache {
		if now.Sub(snapshot.usedAt) >= decodedSRSIdleTTL {
			m.deleteSnapshotLocked(id)
		}
	}
}

func (m *Manager) scheduleSnapshotCleanupLocked() {
	if m.snapshotTimer != nil {
		return
	}
	m.snapshotTimer = time.AfterFunc(decodedSRSIdleTTL, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.snapshotTimer = nil
		m.pruneSnapshotsLocked(time.Now())
		if len(m.snapshotCache) > 0 {
			m.scheduleSnapshotCleanupLocked()
		}
	})
}
