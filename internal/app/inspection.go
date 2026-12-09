package app

import (
	"context"
	"errors"
	"sync"

	"ferry/internal/ipc"
	"ferry/internal/telemetry"
)

type latencyValue struct {
	Milliseconds int    `json:"latencyMs"`
	Status       string `json:"status"`
	Source       string `json:"source,omitempty"`
}
type inspectionState struct {
	mu                sync.Mutex
	view              telemetryView
	latencies         map[string]latencyValue
	connectionsPaused bool
	logsPaused        bool
	demandGated       bool
	activePage        string
	connsActive       bool
	logsActive        bool
	viewStateHook     func(page string, connsActive, logsActive bool)
	previous          map[string]telemetry.Connection
	logs              []telemetry.LogEntry
	logRead           sync.Mutex
	logSource         string
	logCursor         int64
	logHigh           int64
	logGap            bool
	displaySeq        int64
}

// EnableTelemetryDemandGate gates high-frequency connections/logs pushes behind
// explicit frontend view activation (used by the desktop host to keep idle
// pages free of unnecessary WebView2 IPC traffic).
func (s *Session) EnableTelemetryDemandGate() {
	s.inspection.mu.Lock()
	s.inspection.demandGated = true
	if s.inspection.activePage == "" {
		s.inspection.activePage = "overview"
	}
	s.inspection.mu.Unlock()
}

func (s *Session) IsTelemetryDemandGated() bool {
	s.inspection.mu.Lock()
	defer s.inspection.mu.Unlock()
	return s.inspection.demandGated
}

func (s *Session) ActivePage() string {
	s.inspection.mu.Lock()
	defer s.inspection.mu.Unlock()
	if s.inspection.activePage == "" {
		return "overview"
	}
	return s.inspection.activePage
}

func (s *Session) SetViewStateHook(hook func(page string, connsActive, logsActive bool)) {
	s.inspection.mu.Lock()
	s.inspection.viewStateHook = hook
	s.inspection.mu.Unlock()
}

func (s *Session) SetViewState(page string, connsActive, logsActive bool) {
	if page == "" {
		page = "overview"
	}
	s.inspection.mu.Lock()
	if s.inspection.view.demand.Revision != 0 {
		s.inspection.mu.Unlock()
		return
	}
	s.inspection.activePage = page
	s.inspection.connsActive = connsActive
	s.inspection.logsActive = logsActive
	if !connsActive {
		s.inspection.previous = nil
	}
	hook := s.inspection.viewStateHook
	s.inspection.mu.Unlock()
	if hook != nil {
		hook(page, connsActive, logsActive)
	}
}

func (s *Session) inspector() (ipc.Inspector, error) {
	inspector, ok := s.remote.(ipc.Inspector)
	if !ok {
		return nil, errors.New("当前内核不支持此功能")
	}
	return inspector, nil
}

func (c *Core) LatencyTest(ctx context.Context, ids []string) (map[string]int, error) {
	c.session.mu.Lock()
	if len(ids) == 0 || len(ids) > 1024 {
		c.session.mu.Unlock()
		return nil, errors.New("请选择需要测速的节点")
	}
	known := map[string]bool{}
	for _, node := range c.session.config.Nodes {
		known[node.ID] = true
	}
	for _, id := range ids {
		if !known[id] {
			c.session.mu.Unlock()
			return nil, errors.New("测速节点不存在")
		}
	}
	inspector, err := c.session.inspector()
	c.session.mu.Unlock()
	if err != nil {
		return nil, err
	}
	result := map[string]int{}
	for start := 0; start < len(ids); start += 32 {
		batch := ids[start:min(start+32, len(ids))]
		c.session.markTesting(batch)
		values, err := inspector.LatencyTest(ctx, batch)
		for _, id := range batch {
			result[id] = -1
			if value, ok := values[id]; ok {
				result[id] = value
			}
		}
		c.session.markLatency(batch, result)
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

func (s *Session) markTesting(ids []string) {
	values := map[string]latencyValue{}
	for _, id := range ids {
		values[id] = latencyValue{Milliseconds: -1, Status: "testing"}
	}
	s.setLatencies(values)
}
func (s *Session) markLatency(ids []string, delays map[string]int) {
	s.markLatencyWithSource(ids, delays, "http")
}
func (s *Session) markLatencyWithSource(ids []string, delays map[string]int, source string) {
	values := map[string]latencyValue{}
	for _, id := range ids {
		status := "ok"
		if delays[id] < 0 {
			status = "timeout"
		}
		values[id] = latencyValue{Milliseconds: delays[id], Status: status, Source: source}
	}
	s.setLatencies(values)
}
func (s *Session) setLatencies(values map[string]latencyValue) {
	s.inspection.mu.Lock()
	if s.inspection.latencies == nil {
		s.inspection.latencies = map[string]latencyValue{}
	}
	for id, value := range values {
		s.inspection.latencies[id] = value
	}
	s.inspection.mu.Unlock()
	s.emit("nodes:latency", values)
}
