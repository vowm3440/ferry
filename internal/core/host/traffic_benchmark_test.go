package host

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"ferry/internal/telemetry"
	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	M "github.com/sagernet/sing/common/metadata"
)

var benchmarkSnapshotSink rawConnectionsPayload
var benchmarkConnectionsSink []telemetry.Connection
var benchmarkConnectionsJSONSink []byte

func BenchmarkTrafficSnapshotAndConnections(b *testing.B) {
	for _, count := range []int{100, 1000, 10000} {
		metadata := benchmarkTrafficMetadata(b, count)
		b.Run(fmt.Sprintf("snapshot-rebuild/conns-%d", count), func(b *testing.B) {
			running := &instance{traffic: &testTrafficController{metadata: metadata}}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				snapshot, err := running.snapshotConnections(context.Background())
				if err != nil {
					b.Fatal(err)
				}
				benchmarkSnapshotSink = snapshot
			}
		})
		b.Run(fmt.Sprintf("snapshot-cached/conns-%d", count), func(b *testing.B) {
			host, _ := cacheTestHost(&testTrafficController{metadata: metadata})
			if _, err := host.Snapshot(context.Background()); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := host.Snapshot(context.Background()); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("connections-cached/conns-%d", count), func(b *testing.B) {
			host, _ := cacheTestHost(&testTrafficController{metadata: metadata})
			if _, err := host.Connections(context.Background()); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := host.Connections(context.Background()); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("connections-rebuild/conns-%d", count), func(b *testing.B) {
			h, _ := cacheTestHost(&testTrafficController{metadata: metadata})
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				h.mu.Lock()
				h.connCache, h.connCacheAt = nil, time.Time{}
				h.mu.Unlock()
				var err error
				benchmarkConnectionsSink, err = h.Connections(context.Background())
				if err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("connections-json-cached/conns-%d", count), func(b *testing.B) {
			h, _ := cacheTestHost(&testTrafficController{metadata: metadata})
			if _, err := h.ConnectionsJSON(context.Background()); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				var err error
				benchmarkConnectionsJSONSink, err = h.ConnectionsJSON(context.Background())
				if err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("connections-json-typed-cached/conns-%d", count), func(b *testing.B) {
			h, _ := cacheTestHost(&testTrafficController{metadata: metadata})
			if _, err := h.Connections(context.Background()); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				connections, err := h.Connections(context.Background())
				if err != nil {
					b.Fatal(err)
				}
				benchmarkConnectionsJSONSink, err = json.Marshal(connections)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("connections-json-rebuild/conns-%d", count), func(b *testing.B) {
			h, _ := cacheTestHost(&testTrafficController{metadata: metadata})
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				h.mu.Lock()
				h.connCache, h.connCacheAt = nil, time.Time{}
				h.mu.Unlock()
				var err error
				benchmarkConnectionsJSONSink, err = h.ConnectionsJSON(context.Background())
				if err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("connections-json-typed-rebuild/conns-%d", count), func(b *testing.B) {
			h, _ := cacheTestHost(&testTrafficController{metadata: metadata})
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				h.mu.Lock()
				h.connCache, h.connCacheAt = nil, time.Time{}
				h.mu.Unlock()
				connections, err := h.Connections(context.Background())
				if err != nil {
					b.Fatal(err)
				}
				benchmarkConnectionsJSONSink, err = json.Marshal(connections)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func benchmarkTrafficMetadata(b *testing.B, count int) []*trafficcontrol.TrackerMetadata {
	b.Helper()
	metadata := make([]*trafficcontrol.TrackerMetadata, count)
	for index := range metadata {
		id, err := uuid.FromString(fmt.Sprintf("%08x-2222-4333-8444-%012x", index+1, index+1))
		if err != nil {
			b.Fatal(err)
		}
		up, down := new(atomic.Int64), new(atomic.Int64)
		up.Store(int64(index + 10))
		down.Store(int64(index + 100))
		metadata[index] = &trafficcontrol.TrackerMetadata{
			ID: id,
			Metadata: adapter.InboundContext{
				Network: "tcp", Domain: "example.com", Inbound: "mixed", InboundType: "mixed",
				Destination: M.Socksaddr{Fqdn: "example.com", Port: 443},
				ProcessInfo: &adapter.ConnectionOwner{ProcessPath: `C:\Apps\test.exe`, UserId: -1},
			},
			CreatedAt: time.Unix(1767225600, 0), Upload: up, Download: down,
			Chain: []string{"test"}, Outbound: "test", OutboundType: "socks",
		}
	}
	return metadata
}
