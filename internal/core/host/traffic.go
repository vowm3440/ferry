package host

import (
	"context"
	"errors"
	"path/filepath"
	"runtime/metrics"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	C "github.com/sagernet/sing-box/constant"
	F "github.com/sagernet/sing/common/format"
)

const connectionsCacheTTL = 450 * time.Millisecond

type trafficController interface {
	Total() (int64, int64)
	ConnectionsLen() int
	Connections() []*trafficcontrol.TrackerMetadata
	Connection(uuid.UUID) trafficcontrol.Tracker
	CloseAllConnections()
}

type rawConnectionsPayload struct {
	UploadTotal   int64 `json:"uploadTotal"`
	DownloadTotal int64 `json:"downloadTotal"`
	Memory        int64 `json:"memory"`
	connections   []connectionSnapshotSource
	active        int64
	topApps       []AppUsage
	generation    uint64
	projection    *connectionProjection
}

type connectionFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	payload rawConnectionsPayload
	err     error
}

type connectionSnapshotSource struct {
	metadata         *trafficcontrol.TrackerMetadata
	upload, download int64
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
	generation := flight.payload.generation
	flight.payload, flight.err = running.snapshotConnections(ctx)
	flight.payload.generation = generation
	flight.cancel()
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

func (i *instance) snapshotConnections(ctx context.Context) (rawConnectionsPayload, error) {
	if ctx.Err() != nil {
		return rawConnectionsPayload{}, errCanceled
	}
	if i.traffic == nil {
		return rawConnectionsPayload{}, errors.New("traffic manager unavailable")
	}
	up, down := i.traffic.Total()
	metadata := i.traffic.Connections()
	if ctx.Err() != nil {
		return rawConnectionsPayload{}, errCanceled
	}
	payload := rawConnectionsPayload{UploadTotal: up, DownloadTotal: down,
		Memory: goMemoryBytes(), connections: make([]connectionSnapshotSource, 0, len(metadata)),
		projection: new(connectionProjection)}
	apps := make(topAppAccumulator, min(len(metadata), 32))
	for _, item := range metadata {
		if ctx.Err() != nil {
			return rawConnectionsPayload{}, errCanceled
		}
		if item == nil || item.OutboundType == C.TypeDNS {
			continue
		}
		upload, download := item.Upload.Load(), item.Download.Load()
		payload.connections = append(payload.connections, connectionSnapshotSource{metadata: item, upload: upload, download: download})
		payload.active++
		apps.addUsage(trackerProcessPath(item.Metadata.ProcessInfo), upload, download)
	}
	payload.topApps = apps.result()
	return payload, nil
}

func rawConnectionFromTracker(item *trafficcontrol.TrackerMetadata, upload, download int64) rawConnection {
	connection := rawConnection{ID: item.ID.String(), Upload: upload, Download: download,
		Start: item.CreatedAt, Chains: item.Chain, Rule: item.Rule}
	connection.Metadata.Network = item.Metadata.Network
	connection.Metadata.Host = item.Metadata.Domain
	if connection.Metadata.Host == "" {
		connection.Metadata.Host = item.Metadata.Destination.Fqdn
	}
	connection.Metadata.DestinationIP = item.Metadata.Destination.Addr.String()
	connection.Metadata.DestinationPort = item.Metadata.Destination.Port
	connection.Metadata.ProcessPath = trackerProcessPath(item.Metadata.ProcessInfo)
	connection.Metadata.InboundName = trackerInbound(item.Metadata)
	return connection
}

func trackerRule(rule adapter.Rule) string {
	if rule == nil {
		return "final"
	}
	return F.ToString(rule, " => ", rule.Action())
}

func trackerInbound(metadata adapter.InboundContext) string {
	if metadata.Inbound == "" {
		return metadata.InboundType
	}
	return metadata.InboundType + "/" + metadata.Inbound
}

func trackerProcessPath(owner *adapter.ConnectionOwner) string {
	if owner == nil {
		return ""
	}
	path := owner.ProcessPath
	if path == "" && len(owner.AndroidPackageNames) > 0 {
		path = owner.AndroidPackageNames[0]
	}
	if path == "" && owner.UserId != -1 {
		return F.ToString(owner.UserId)
	}
	if owner.UserName != "" {
		return F.ToString(path, " (", owner.UserName, ")")
	}
	if owner.UserId != -1 {
		return F.ToString(path, " (", owner.UserId, ")")
	}
	return path
}

func goMemoryBytes() int64 {
	samples := [2]metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}, {Name: "/memory/classes/heap/stacks:bytes"}}
	metrics.Read(samples[:])
	return int64(samples[0].Value.Uint64() + samples[1].Value.Uint64())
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
	snapshot := connectionSnapshot{UploadTotal: payload.UploadTotal, DownloadTotal: payload.DownloadTotal,
		Memory: payload.Memory, ActiveConns: payload.active}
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

type topAppAccumulator map[string]AppUsage

func (a topAppAccumulator) add(connection rawConnection) {
	a.addUsage(connection.Metadata.ProcessPath, connection.Upload, connection.Download)
}

func (a topAppAccumulator) addUsage(path string, upload, download int64) {
	name := strings.TrimSpace(path)
	if name != "" {
		name = filepath.Base(name)
	}
	usage := a[name]
	usage.Name = name
	usage.TotalBytes += max(int64(0), upload) + max(int64(0), download)
	usage.Conns++
	a[name] = usage
}

func (a topAppAccumulator) result() []AppUsage {
	list := make([]AppUsage, 0, len(a))
	for _, usage := range a {
		list = append(list, usage)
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
	return list[:min(len(list), 5)]
}

func computeTopApps(conns []rawConnection) []AppUsage {
	apps := make(topAppAccumulator, min(len(conns), 32))
	for _, connection := range conns {
		apps.add(connection)
	}
	return apps.result()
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
