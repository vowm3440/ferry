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
	h.mu.RLock()
	if h.current == running && h.connCache != nil && time.Since(h.connCacheAt) < connectionsCacheTTL {
		cached := h.connCache
		h.mu.RUnlock()
		return cached, nil
	}
	h.mu.RUnlock()
	var payload rawConnectionsPayload
	if err := running.request(ctx, http.MethodGet, "/connections", nil, &payload); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.current == running {
		h.connCache = &payload
		h.connCacheAt = time.Now()
	}
	h.mu.Unlock()
	return &payload, nil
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
	result.UpHistory = append([]int64(nil), result.UpHistory...)
	result.DownHistory = append([]int64(nil), result.DownHistory...)
	result.TopApps = computeTopApps(payload.Connections)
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
	if snapshot.UploadTotal < h.totalUpload || snapshot.DownloadTotal < h.totalDownload {
		return
	}
	if snapshot.HasProxyTotals && (snapshot.ProxyDownloadTotal < h.traffic.TotalDown || snapshot.ProxyUploadTotal < h.traffic.TotalUp) {
		return
	}
	now := time.Now()
	seconds := now.Sub(h.sampledAt).Seconds()
	if seconds >= 1 {
		h.traffic.Up = max(0, int64(float64(snapshot.UploadTotal-h.rateUpload)/seconds))
		h.traffic.Down = max(0, int64(float64(snapshot.DownloadTotal-h.rateDownload)/seconds))
		pushHistory(h.traffic.UpHistory, h.traffic.Up, int(seconds))
		pushHistory(h.traffic.DownHistory, h.traffic.Down, int(seconds))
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

func pushHistory(history []int64, value int64, seconds int) {
	seconds = min(seconds, len(history))
	copy(history, history[seconds:])
	clear(history[len(history)-seconds:])
	history[len(history)-1] = value
}

func zeroTraffic() Traffic {
	return Traffic{UpHistory: make([]int64, 60), DownHistory: make([]int64, 60)}
}
