package app

import (
	"context"
	"errors"
	"slices"
	"sort"

	"ferry/internal/telemetry"
)

type Connections struct{ session *Session }

func (s *Session) Connections() *Connections { return &Connections{s} }
func (c *Connections) Pause(_ context.Context, on bool) error {
	c.session.inspection.mu.Lock()
	defer c.session.inspection.mu.Unlock()
	c.session.inspection.connectionsPaused = on
	return nil
}

// ReleaseHiddenCaches drops transient telemetry caches when the GUI hides to tray.
func (s *Session) ReleaseHiddenCaches() {
	s.inspection.mu.Lock()
	s.inspection.previous = nil
	s.inspection.mu.Unlock()
}
func (c *Connections) Snapshot(ctx context.Context) ([]telemetry.Connection, error) {
	inspector, err := c.session.inspector()
	if err != nil {
		return nil, err
	}
	return inspector.Connections(ctx)
}
func (c *Connections) Close(ctx context.Context, id string) error {
	if id == "" {
		return errors.New("请选择连接")
	}
	inspector, err := c.session.inspector()
	if err != nil {
		return err
	}
	return inspector.CloseConnection(ctx, id)
}
func (c *Connections) CloseAll(ctx context.Context) error {
	inspector, err := c.session.inspector()
	if err != nil {
		return err
	}
	return inspector.CloseConnection(ctx, "")
}

type connectionDelta struct {
	Items   []telemetry.Connection `json:"items"`
	Added   []telemetry.Connection `json:"added"`
	Updated []telemetry.Connection `json:"updated"`
	Removed []string               `json:"removed"`
}

func (s *Session) pollConnections(ctx context.Context) {
	s.inspection.mu.Lock()
	paused := s.inspection.connectionsPaused
	s.inspection.mu.Unlock()
	if paused {
		return
	}
	items, err := s.Connections().Snapshot(ctx)
	if err != nil {
		return
	}
	s.inspection.mu.Lock()
	if len(items) == 0 && len(s.inspection.previous) == 0 {
		s.inspection.mu.Unlock()
		return
	}
	delta := connectionDelta{Items: items, Added: []telemetry.Connection{}, Updated: []telemetry.Connection{}, Removed: []string{}}
	next := map[string]telemetry.Connection{}
	for _, item := range items {
		next[item.ID] = item
		old, ok := s.inspection.previous[item.ID]
		if !ok {
			delta.Added = append(delta.Added, item)
		} else if !connectionEqual(old, item) {
			delta.Updated = append(delta.Updated, item)
		}
	}
	for id := range s.inspection.previous {
		if _, ok := next[id]; !ok {
			delta.Removed = append(delta.Removed, id)
		}
	}
	s.inspection.previous = next
	s.inspection.mu.Unlock()
	sort.Strings(delta.Removed)
	s.emit("connections:snapshot", delta)
}

func connectionEqual(a, b telemetry.Connection) bool {
	return a.ID == b.ID &&
		a.Up == b.Up &&
		a.Down == b.Down &&
		a.Host == b.Host &&
		a.Port == b.Port &&
		a.Network == b.Network &&
		a.Inbound == b.Inbound &&
		a.Process == b.Process &&
		a.ProcessPath == b.ProcessPath &&
		a.RuleID == b.RuleID &&
		a.RuleName == b.RuleName &&
		a.RuleDetail == b.RuleDetail &&
		a.Action == b.Action &&
		a.OutboundTag == b.OutboundTag &&
		a.StartAt == b.StartAt &&
		slices.Equal(a.Chain, b.Chain)
}

func (s *Session) PollTelemetry(ctx context.Context) {
	s.pollConnections(ctx)
	_ = s.pollLogs(ctx, true) // Remote errors are reflected by core:state; never invent log entries.
}

// ResetTelemetryOnStop flushes remaining logs once after the core leaves
// running state and clears the previous connection snapshot cache.
func (s *Session) ResetTelemetryOnStop(ctx context.Context) {
	_ = s.pollLogs(ctx, true)
	s.inspection.mu.Lock()
	s.inspection.previous = nil
	s.inspection.mu.Unlock()
}
