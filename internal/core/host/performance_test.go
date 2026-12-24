package host

import (
	"context"
	"testing"
	"unsafe"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	C "github.com/sagernet/sing-box/constant"
)

var performanceConn any

func TestProxyTrafficCountersUseCacheLineSeparation(t *testing.T) {
	separation := unsafe.Offsetof(proxyTrafficTracker{}.download) - unsafe.Offsetof(proxyTrafficTracker{}.upload)
	if separation < 64 {
		t.Fatalf("upload/download counters are only %d bytes apart", separation)
	}
}

func TestProxyTrackerReusesCounterCallbacks(t *testing.T) {
	tracker := &proxyTrafficTracker{}
	proxy := &stubOutbound{typ: C.TypeSOCKS, tag: "n1"}
	allocations := testing.AllocsPerRun(100, func() {
		performanceConn = tracker.RoutedConnection(context.Background(), benchmarkNetConn{}, adapter.InboundContext{}, nil, proxy)
	})
	if allocations > 4 {
		t.Fatalf("TCP wrapping allocated %.0f objects, want at most 4", allocations)
	}
	allocations = testing.AllocsPerRun(100, func() {
		performanceConn = tracker.RoutedPacketConnection(context.Background(), benchmarkPacketConn{}, adapter.InboundContext{}, nil, proxy)
	})
	if allocations > 1 {
		t.Fatalf("UDP wrapping allocated %.0f objects, want at most 1", allocations)
	}
}

func TestOverviewSnapshotDoesNotProjectConnectionDetails(t *testing.T) {
	metadata := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 8, 3)
	h, running := cacheTestHost(&testTrafficController{metadata: []*trafficcontrol.TrackerMetadata{metadata}})
	value, err := h.Snapshot(t.Context())
	if err != nil || value.ActiveConns != 1 || len(value.TopApps) != 1 || value.TopApps[0].TotalBytes != 11 {
		t.Fatalf("overview: %+v, %v", value, err)
	}
	if h.connCache.projection.items != nil {
		t.Fatal("overview constructed full connection details")
	}
	allocations := testing.AllocsPerRun(100, func() {
		_, _ = running.snapshotConnections(context.Background())
	})
	if allocations > 6 {
		t.Fatalf("overview rebuild allocated %.0f objects, want at most 6", allocations)
	}
}

func TestConnectionProjectionKeepsSnapshotByteCountsStable(t *testing.T) {
	metadata := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 8, 3)
	h, _ := cacheTestHost(&testTrafficController{metadata: []*trafficcontrol.TrackerMetadata{metadata}})
	if _, err := h.Snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	metadata.Upload.Store(90)
	metadata.Download.Store(30)
	connections, err := h.Connections(t.Context())
	if err != nil || len(connections) != 1 || connections[0].Up != 8 || connections[0].Down != 3 {
		t.Fatalf("connection counts changed within cached snapshot: %+v, %v", connections, err)
	}
}
