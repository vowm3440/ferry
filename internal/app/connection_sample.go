package app

import (
	"slices"
	"time"

	"ferry/internal/telemetry"
)

func (s *connectionStream) withSlot(c telemetry.Connection, slot uint64) StreamItem {
	c.Chain = slices.Clone(c.Chain)
	return StreamItem{Slot: slot, Connection: c}
}

func (s *connectionStream) add(c telemetry.Connection) StreamItem {
	s.nextSlot++
	return s.withSlot(c, s.nextSlot)
}

func (s *connectionStream) baseline(items []telemetry.Connection, at time.Time) StreamBaseline {
	base := StreamBaseline{StreamCursor: s.cursor, Items: make([]StreamItem, 0, len(items))}
	s.entries = make(map[string]StreamItem, len(items))
	for _, c := range items {
		entry := s.add(c)
		s.entries[c.ID] = entry
		base.Items = append(base.Items, entry)
	}
	s.lastSample, s.settled = at, len(items) == 0
	return base
}

func (s *connectionStream) update(f *StreamFrame, c telemetry.Connection) StreamItem {
	old, exists := s.entries[c.ID]
	if !exists {
		item := s.add(c)
		f.Upsert = append(f.Upsert, item)
		return item
	}
	prevUp, prevDown := old.Up, old.Down
	old.Up, old.Down = c.Up, c.Down
	if !connectionEqual(old.Connection, c) {
		item := s.withSlot(c, old.Slot)
		f.Upsert = append(f.Upsert, item)
		return item
	}
	if prevUp != c.Up || prevDown != c.Down {
		f.Counters = append(f.Counters, [3]int64{int64(old.Slot), c.Up, c.Down})
	}
	return old
}

func (s *connectionStream) sample(items []telemetry.Connection, at time.Time) *StreamFrame {
	f := &StreamFrame{StreamCursor: s.cursor, SampleMS: max(1, at.Sub(s.lastSample).Milliseconds())}
	s.lastSample = at
	next := make(map[string]StreamItem, len(items))
	for _, c := range items {
		next[c.ID] = s.update(f, c)
	}
	for id, old := range s.entries {
		if _, exists := next[id]; !exists {
			f.Removed = append(f.Removed, old.Slot)
		}
	}
	s.entries = next
	if len(f.Upsert)+len(f.Counters)+len(f.Removed) == 0 {
		if s.settled {
			return nil
		}
		f.Settled, s.settled = true, true
	} else {
		s.settled = len(next) == 0
	}
	s.cursor.Seq++
	f.Seq = s.cursor.Seq
	s.pending = f
	return f
}
