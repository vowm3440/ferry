package host

import (
	"context"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const connectionsCacheTTL = 450 * time.Millisecond

type rawConnectionsPayload struct {
	UploadTotal   int64           `json:"uploadTotal"`
	DownloadTotal int64           `json:"downloadTotal"`
	Memory        int64           `json:"memory"`
	Connections   []rawConnection `json:"connections"`
	topApps       []AppUsage
	generation    uint64
}

type connectionFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	payload rawConnectionsPayload
	err     error
}

type connectionSnapshot struct {
	UploadTotal        int64
	DownloadTotal      int64
	ProxyUploadTotal   int64
	ProxyDownloadTotal int64
	HasProxyTotals     bool
	Memory             int64
	ActiveConns        int64
}

func (h *Host) fetchRawConnections(ctx context.Context, running *instance) (*rawConnectionsPayload, error) {
	if ctx.Err() != nil {
		return nil, errCanceled
	}
	h.mu.Lock()
	if h.current != running {
		h.mu.Unlock()
		return nil, errStopped
	}
	if h.connCache != nil && time.Since(h.connCacheAt) < connectionsCacheTTL {
		cached := h.connCache
		h.mu.Unlock()
		return cached, nil
	}
	flight := h.connFlight
	if flight == nil {
		// Only the host can invalidate the shared request. Each caller may
		// independently stop waiting without interrupting other callers.
		upstream, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		flight = &connectionFlight{done: make(chan struct{}), cancel: cancel}
		flight.payload.generation = h.connCacheGen
		h.connFlight = flight
		go h.loadConnections(upstream, running, flight)
	}
	h.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, errCanceled
	case <-flight.done:
		if flight.err != nil {
			return nil, flight.err
		}
		return &flight.payload, nil
	}
}

func (h *Host) loadConnections(ctx context.Context, running *instance, flight *connectionFlight) {
	flight.err = running.request(ctx, http.MethodGet, "/connections", nil, &flight.payload)
	flight.cancel()
	if flight.err == nil {
		flight.payload.topApps = computeTopApps(flight.payload.Connections)
	}
	h.mu.Lock()
	if h.current == running && h.connCacheGen == flight.payload.generation {
		h.connFlight = nil
		if flight.err == nil {
			h.connCache = &flight.payload
			h.connCacheAt = time.Now()
		}
	} else {
		flight.err = errCanceled
	}
	h.mu.Unlock()
	close(flight.done)
}

func (h *Host) invalidateConnectionsLocked() {
	h.connCacheGen++
	if h.connFlight != nil {
		h.connFlight.cancel()
	}
	h.connFlight, h.connCache = nil, nil
	h.connCacheAt = time.Time{}
}

func (h *Host) Snapshot(ctx context.Context) (Traffic, error) {
	if ctx.Err() != nil {
		return zeroTraffic(), errCanceled
	}
	running := h.active()
	if running == nil {
		return zeroTraffic(), nil
	}
	payload, err := h.fetchRawConnections(ctx, running)
	if err != nil {
		return zeroTraffic(), err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.current != running {
		return zeroTraffic(), nil
	}
	if payload.generation != h.connCacheGen {
		return zeroTraffic(), errCanceled
	}
	snapshot := connectionSnapshot{
		UploadTotal:   payload.UploadTotal,
		DownloadTotal: payload.DownloadTotal,
		Memory:        payload.Memory,
		ActiveConns:   int64(len(payload.Connections)),
	}
	if running.proxyTraffic != nil {
		snapshot.ProxyUploadTotal = running.proxyTraffic.Upload()
		snapshot.ProxyDownloadTotal = running.proxyTraffic.Download()
		snapshot.HasProxyTotals = true
	}
	h.updateTraffic(snapshot)
	result := h.traffic
	result.UpHistory = append([]int64{}, result.UpHistory...)
	result.DownHistory = append([]int64{}, result.DownHistory...)
	result.TopApps = slices.Clone(payload.topApps)
	return result, nil
}

func computeTopApps(conns []rawConnection) []AppUsage {
	if len(conns) == 0 {
		return nil
	}
	byName := make(map[string]*AppUsage, min(len(conns), 32))
	for _, c := range conns {
		name := ""
		if p := strings.TrimSpace(c.Metadata.ProcessPath); p != "" {
			name = filepath.Base(p)
		}
		bytes := max(int64(0), c.Upload) + max(int64(0), c.Download)
		entry := byName[name]
		if entry == nil {
			byName[name] = &AppUsage{Name: name, TotalBytes: bytes, Conns: 1}
		} else {
			entry.TotalBytes += bytes
			entry.Conns++
		}
	}
	list := make([]AppUsage, 0, len(byName))
	for _, v := range byName {
		list = append(list, *v)
	}
	slices.SortFunc(list, func(a, b AppUsage) int {
		if a.TotalBytes != b.TotalBytes {
			if b.TotalBytes > a.TotalBytes {
				return 1
			}
			return -1
		}
		if a.Conns != b.Conns {
			return b.Conns - a.Conns
		}
		return strings.Compare(a.Name, b.Name)
	})
	if len(list) > 5 {
		list = list[:5]
	}
	return list
}

func (h *Host) updateTraffic(snapshot connectionSnapshot) {
	h.updateTrafficAt(snapshot, time.Now())
}

func (h *Host) updateTrafficAt(snapshot connectionSnapshot, now time.Time) {
	if snapshot.UploadTotal < h.totalUpload || snapshot.DownloadTotal < h.totalDownload {
		return
	}
	if snapshot.HasProxyTotals && (snapshot.ProxyDownloadTotal < h.traffic.TotalDown || snapshot.ProxyUploadTotal < h.traffic.TotalUp) {
		return
	}
	elapsed := now.Sub(h.sampledAt)
	if elapsed >= time.Second {
		seconds := elapsed.Seconds()
		h.traffic.Up = max(0, int64(float64(snapshot.UploadTotal-h.rateUpload)/seconds))
		h.traffic.Down = max(0, int64(float64(snapshot.DownloadTotal-h.rateDownload)/seconds))
		bins := int(now.Unix() - h.sampledAt.Unix())
		// Two seconds is the regular unfocused cadence. After a gap beyond its scheduling
		// tolerance, cumulative counters cannot describe the recent per-second history.
		if elapsed > 3*time.Second {
			bins = 0
			h.traffic.Up, h.traffic.Down = 0, 0
		}
		h.traffic.UpHistory = pushHistory(h.traffic.UpHistory, h.traffic.Up, bins)
		h.traffic.DownHistory = pushHistory(h.traffic.DownHistory, h.traffic.Down, bins)
		h.sampledAt = now
		h.rateUpload, h.rateDownload = snapshot.UploadTotal, snapshot.DownloadTotal
	}
	h.totalUpload, h.totalDownload = snapshot.UploadTotal, snapshot.DownloadTotal
	totalUp, totalDown := snapshot.UploadTotal, snapshot.DownloadTotal
	if snapshot.HasProxyTotals {
		totalUp, totalDown = snapshot.ProxyUploadTotal, snapshot.ProxyDownloadTotal
	}
	h.traffic.TotalUp, h.traffic.TotalDown = totalUp, totalDown
	h.traffic.ActiveConns, h.traffic.MemoryBytes = snapshot.ActiveConns, snapshot.Memory
	h.state.MemoryBytes = snapshot.Memory
}

func pushHistory(history []int64, value int64, seconds int) []int64 {
	if seconds <= 0 {
		return history[:0]
	}
	seconds = min(seconds, 60)
	keep := min(len(history), 60-seconds)
	copy(history, history[len(history)-keep:])
	history = history[:keep]
	for range seconds {
		history = append(history, value)
	}
	return history
}

func zeroTraffic() Traffic {
	return Traffic{UpHistory: make([]int64, 60), DownHistory: make([]int64, 60)}
}
