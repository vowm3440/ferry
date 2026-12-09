package app

import (
	"context"
	"crypto/rand"
	"errors"
)

var errExpiredView = errors.New("遥测视图已变更，请重新同步")

// ViewDemand belongs to a single native document. Retrying the identical
// revision is idempotent, including when its first reply was lost.
type ViewDemand struct {
	Lease       string `json:"lease"`
	Revision    uint64 `json:"revision"`
	Page        string `json:"page"`
	ConnsActive bool   `json:"connsActive"`
	LogsActive  bool   `json:"logsActive"`
}

type telemetryView struct {
	window  uint64
	visible bool
	lease   string
	demand  ViewDemand
	epoch   uint64
	stream  *connectionStream
}

func (i *inspectionState) expireDocument() {
	i.view.lease = ""
	i.view.demand = ViewDemand{}
	i.view.stream = nil
	i.previous = nil
	i.activePage = "overview"
	i.connsActive = false
	i.logsActive = false
}

// SetTelemetryWindow is called by the native window controller. A hidden
// document must reassert its intent on restore before streaming can resume.
func (s *Session) SetTelemetryWindow(generation uint64, visible bool) {
	i := &s.inspection
	i.mu.Lock()
	v := &i.view
	resume := ""
	switch {
	case generation == 0 || generation < v.window:
	case generation != v.window:
		i.expireDocument()
		v.window, v.visible = generation, visible
	case visible != v.visible:
		v.visible = visible
		if visible {
			resume = v.lease
		} else {
			v.stream, i.previous = nil, nil
			if v.demand.Revision != 0 {
				i.connsActive, i.logsActive = false, false
			}
		}
	}
	i.mu.Unlock()
	if resume != "" {
		s.emit("telemetry:resume", resume)
	}
}

// BeginTelemetryDocument is issued during main-document navigation, never by
// a frontend RPC. Reloading the same window also retires the preceding lease.
func (s *Session) BeginTelemetryDocument(generation uint64) string {
	i := &s.inspection
	i.mu.Lock()
	defer i.mu.Unlock()
	if generation == 0 || generation != i.view.window {
		return ""
	}
	i.expireDocument()
	i.view.lease = rand.Text()
	return i.view.lease
}

func (w *Window) SetViewDemand(_ context.Context, d ViewDemand) error {
	i := &w.session.inspection
	i.mu.Lock()
	v := &i.view
	if !i.demandGated || d.Lease == "" || d.Lease != v.lease || d.Revision == 0 || d.Revision < v.demand.Revision {
		i.mu.Unlock()
		return errExpiredView
	}
	if d.Revision == v.demand.Revision {
		identical := d == v.demand
		i.mu.Unlock()
		if !identical {
			return errExpiredView
		}
		return nil
	}
	v.demand = d
	v.stream, i.previous = nil, nil
	i.activePage = d.Page
	i.connsActive = v.visible && d.Page == "conns" && d.ConnsActive
	i.logsActive = v.visible && d.Page == "logs" && d.LogsActive
	hook, conns, logs := i.viewStateHook, i.connsActive, i.logsActive
	i.mu.Unlock()
	if hook != nil {
		hook(d.Page, conns, logs)
	}
	return nil
}

// InvalidateConnectionStream retires remote reads when the core changes.
func (s *Session) InvalidateConnectionStream() {
	i := &s.inspection
	i.mu.Lock()
	i.view.stream, i.previous = nil, nil
	lease := ""
	if i.view.demand.Revision != 0 && i.connsActive {
		i.connsActive = false
		lease = i.view.lease
	}
	i.mu.Unlock()
	if lease != "" {
		s.emit("telemetry:resume", lease)
	}
}
