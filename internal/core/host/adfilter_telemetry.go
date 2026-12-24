package host

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ferry/internal/core/rulesets"
	"ferry/internal/telemetry"
)

const (
	adFilterRecentCapacity = 256
	adFilterDomainCapacity = 512
)

type adFilterTelemetry struct {
	mode           string
	categories     []string
	dnsBlocked     atomic.Uint64
	routeBlocked   atomic.Uint64
	overflowEvents atomic.Uint64
	mu             sync.Mutex
	recent         []telemetry.AdBlockEvent
	recentNext     int
	domains        map[string]telemetry.AdBlockedDomain
	updatedAt      time.Time
}

func newAdFilterTelemetry(mode string, categories []string) *adFilterTelemetry {
	return &adFilterTelemetry{mode: mode, categories: slices.Clone(categories), recent: make([]telemetry.AdBlockEvent, adFilterRecentCapacity), domains: make(map[string]telemetry.AdBlockedDomain, adFilterDomainCapacity)}
}

func (t *adFilterTelemetry) RecordAdBlock(event telemetry.AdBlockEvent) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(event.Domain), "."))
	if domain == "" || len(domain) > 253 || (event.Layer != "dns" && event.Layer != "route") {
		return
	}
	if event.Time.IsZero() {
		event.Time = time.Now()
	}
	event.Domain = domain
	if event.Category == "" {
		event.Category = "custom"
		if len(t.categories) == 1 {
			event.Category = t.categories[0]
		}
		if len(t.categories) > 1 {
			event.Category = "combined"
		}
	}
	if event.Layer == "dns" {
		t.dnsBlocked.Add(1)
	} else {
		t.routeBlocked.Add(1)
	}
	t.mu.Lock()
	t.recent[t.recentNext] = event
	t.recentNext = (t.recentNext + 1) % len(t.recent)
	if current, ok := t.domains[domain]; ok {
		current.Count++
		current.LastSeen = event.Time
		current.LastLayer = event.Layer
		t.domains[domain] = current
	} else if len(t.domains) < adFilterDomainCapacity {
		t.domains[domain] = telemetry.AdBlockedDomain{Domain: domain, Count: 1, LastSeen: event.Time, LastLayer: event.Layer}
	} else {
		t.overflowEvents.Add(1)
	}
	t.updatedAt = event.Time
	t.mu.Unlock()
}

func (t *adFilterTelemetry) Snapshot(context.Context) telemetry.AdFilterSnapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	recent := make([]telemetry.AdBlockEvent, 0, len(t.recent))
	for i := range t.recent {
		index := (t.recentNext + i) % len(t.recent)
		if !t.recent[index].Time.IsZero() {
			recent = append(recent, t.recent[index])
		}
	}
	top := make([]telemetry.AdBlockedDomain, 0, len(t.domains))
	for _, item := range t.domains {
		top = append(top, item)
	}
	sort.Slice(top, func(i, j int) bool {
		if top[i].Count == top[j].Count {
			return top[i].Domain < top[j].Domain
		}
		return top[i].Count > top[j].Count
	})
	dnsBlocked, routeBlocked := t.dnsBlocked.Load(), t.routeBlocked.Load()
	return telemetry.AdFilterSnapshot{
		Mode: t.mode, Categories: slices.Clone(t.categories), DNSBlocked: dnsBlocked, RouteBlocked: routeBlocked,
		TotalBlocked: dnsBlocked + routeBlocked, Recent: recent, TopDomains: top,
		OverflowEvents: t.overflowEvents.Load(), UpdatedAt: t.updatedAt,
	}
}

func (h *Host) AdFilterSnapshot(ctx context.Context) (telemetry.AdFilterSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return telemetry.AdFilterSnapshot{}, err
	}
	h.mu.RLock()
	current := h.current
	h.mu.RUnlock()
	if current == nil || current.adFilter == nil {
		return telemetry.AdFilterSnapshot{}, nil
	}
	return current.adFilter.Snapshot(ctx), nil
}

func (h *Host) PreviewAdList(ctx context.Context, content []byte) (telemetry.AdListImportPreview, error) {
	if err := ctx.Err(); err != nil {
		return telemetry.AdListImportPreview{}, err
	}
	preview, _, err := rulesets.CompileAdList(content)
	return preview, err
}
