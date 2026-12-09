package app

import (
	"context"
	"time"

	"ferry/internal/telemetry"
)

type StreamCursor struct {
	Lease    string `json:"lease"`
	Revision uint64 `json:"revision"`
	Epoch    uint64 `json:"epoch"`
	Seq      uint64 `json:"seq"`
}

type StreamItem struct {
	Slot uint64 `json:"slot"`
	telemetry.Connection
}

type StreamBaseline struct {
	StreamCursor
	Items []StreamItem `json:"items"`
}

type StreamFrame struct {
	StreamCursor
	SampleMS int64        `json:"sampleMs"`
	Upsert   []StreamItem `json:"upsert,omitempty"`
	Counters [][3]int64   `json:"counters,omitempty"` // [slot, absolute upload, absolute download]
	Removed  []uint64     `json:"removed,omitempty"`
	Settled  bool         `json:"settled,omitempty"`
}

type connectionStream struct {
	cursor     StreamCursor
	lastSample time.Time
	nextSlot   uint64
	entries    map[string]StreamItem
	ready      bool
	reading    bool
	settled    bool
	pending    *StreamFrame
}

func (c *Connections) OpenStream(ctx context.Context, lease string, revision uint64) (StreamBaseline, error) {
	i := &c.session.inspection
	i.mu.Lock()
	v := &i.view
	if !i.connsActive || !v.visible || v.stream != nil || lease == "" || v.lease != lease || revision == 0 || v.demand.Revision != revision {
		i.mu.Unlock()
		return StreamBaseline{}, errExpiredView
	}
	v.epoch++
	stream := &connectionStream{cursor: StreamCursor{Lease: lease, Revision: revision, Epoch: v.epoch}}
	v.stream = stream
	i.mu.Unlock()
	items, err := c.Snapshot(ctx)
	at := time.Now()
	i.mu.Lock()
	defer i.mu.Unlock()
	if v.stream != stream {
		return StreamBaseline{}, errExpiredView
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		v.stream = nil
		return StreamBaseline{}, err
	}
	return stream.baseline(items, at), nil
}

// AckStream(seq=0) announces that the document installed its baseline.
// A duplicate ACK is harmless, while a future ACK cannot skip any changes.
func (c *Connections) AckStream(_ context.Context, ack StreamCursor) error {
	i := &c.session.inspection
	i.mu.Lock()
	defer i.mu.Unlock()
	s := i.view.stream
	if s == nil || s.entries == nil || ack.Lease != s.cursor.Lease || ack.Revision != s.cursor.Revision || ack.Epoch != s.cursor.Epoch {
		return errExpiredView
	}
	if ack.Seq > s.cursor.Seq {
		return errExpiredView
	}
	if ack.Seq == s.cursor.Seq {
		s.pending = nil
		s.ready = true
	}
	return nil
}

// pollConnectionStream returns false until the document negotiates v2. While
// an ACK is outstanding we only replay that immutable frame, without new I/O.
func (s *Session) pollConnectionStream(ctx context.Context) bool {
	i := &s.inspection
	i.mu.Lock()
	if i.view.demand.Revision == 0 {
		i.mu.Unlock()
		return false
	}
	stream := i.view.stream
	if stream == nil || !stream.ready || stream.reading || ctx.Err() != nil {
		i.mu.Unlock()
		return true
	}
	if pending := stream.pending; pending != nil {
		i.mu.Unlock()
		s.emit("connections:frame", *pending)
		return true
	}
	stream.reading = true
	i.mu.Unlock()
	items, err := s.Connections().Snapshot(ctx)
	at := time.Now()
	i.mu.Lock()
	stream.reading = false
	var frame *StreamFrame
	if i.view.stream == stream && err == nil && ctx.Err() == nil {
		frame = stream.sample(items, at)
	}
	i.mu.Unlock()
	if frame != nil {
		s.emit("connections:frame", *frame)
	}
	return true
}
