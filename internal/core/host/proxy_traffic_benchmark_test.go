package host

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

var benchmarkNetConnSink net.Conn
var benchmarkPacketConnSink N.PacketConn

func BenchmarkProxyTrafficByteCounters(b *testing.B) {
	proxy := stubOutbound{typ: C.TypeSOCKS, tag: "n1"}
	metadata := adapter.InboundContext{OutboundChain: []adapter.Outbound{proxy}}
	payload := make([]byte, 128)
	b.Run("tcp-write", func(b *testing.B) {
		tracker := &proxyTrafficTracker{}
		conn := tracker.RoutedConnection(context.Background(), benchmarkNetConn{}, metadata, nil, proxy)
		b.SetBytes(int64(len(payload)))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := conn.Write(payload); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("udp-write", func(b *testing.B) {
		tracker := &proxyTrafficTracker{}
		conn := tracker.RoutedPacketConnection(context.Background(), benchmarkPacketConn{}, metadata, nil, proxy)
		packet := buf.NewSize(len(payload))
		packet.Write(payload)
		b.SetBytes(int64(packet.Len()))
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := conn.WritePacket(packet, M.Socksaddr{}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("tcp-wrap", func(b *testing.B) {
		tracker := &proxyTrafficTracker{}
		conn := &benchmarkNetConn{}
		tracker.RoutedConnection(context.Background(), conn, metadata, nil, proxy)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			benchmarkNetConnSink = tracker.RoutedConnection(context.Background(), conn, metadata, nil, proxy)
		}
	})
	b.Run("udp-wrap", func(b *testing.B) {
		tracker := &proxyTrafficTracker{}
		conn := &benchmarkPacketConn{}
		tracker.RoutedPacketConnection(context.Background(), conn, metadata, nil, proxy)
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			benchmarkPacketConnSink = tracker.RoutedPacketConnection(context.Background(), conn, metadata, nil, proxy)
		}
	})
}

func BenchmarkProxyTrafficBidirectional(b *testing.B) {
	proxy := stubOutbound{typ: C.TypeSOCKS, tag: "n1"}
	for _, udp := range []bool{false, true} {
		b.Run(fmt.Sprintf("udp-%t", udp), func(b *testing.B) {
			tracker := &proxyTrafficTracker{}
			var reader N.CountFunc
			var writer N.CountFunc
			if udp {
				conn := tracker.RoutedPacketConnection(context.Background(), benchmarkPacketConn{}, adapter.InboundContext{}, nil, proxy)
				_, reads := conn.(interface {
					UnwrapPacketReader() (N.PacketReader, []N.CountFunc)
				}).UnwrapPacketReader()
				_, writes := conn.(interface {
					UnwrapPacketWriter() (N.PacketWriter, []N.CountFunc)
				}).UnwrapPacketWriter()
				reader, writer = reads[0], writes[0]
			} else {
				conn := tracker.RoutedConnection(context.Background(), benchmarkNetConn{}, adapter.InboundContext{}, nil, proxy)
				_, reads := conn.(interface {
					UnwrapReader() (io.Reader, []N.CountFunc)
				}).UnwrapReader()
				_, writes := conn.(interface {
					UnwrapWriter() (io.Writer, []N.CountFunc)
				}).UnwrapWriter()
				reader, writer = reads[0], writes[0]
			}
			var direction atomic.Uint64
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				count := reader
				if direction.Add(1)%2 == 0 {
					count = writer
				}
				for pb.Next() {
					count(128)
				}
			})
		})
	}
}

func BenchmarkCounterCacheLinePadding(b *testing.B) {
	for _, padded := range []bool{false, true} {
		b.Run(fmt.Sprintf("padded-%t", padded), func(b *testing.B) {
			var adjacent struct{ up, down atomic.Int64 }
			var separated struct {
				up   atomic.Int64
				_    [120]byte
				down atomic.Int64
			}
			up, down := &adjacent.up, &adjacent.down
			if padded {
				up, down = &separated.up, &separated.down
			}
			var direction atomic.Uint64
			b.ReportAllocs()
			b.RunParallel(func(pb *testing.PB) {
				counter := up
				if direction.Add(1)%2 == 0 {
					counter = down
				}
				for pb.Next() {
					counter.Add(128)
				}
			})
		})
	}
}

type benchmarkNetConn struct{}

func (benchmarkNetConn) Read([]byte) (int, error)          { return 0, io.EOF }
func (benchmarkNetConn) Write(payload []byte) (int, error) { return len(payload), nil }
func (benchmarkNetConn) Close() error                      { return nil }
func (benchmarkNetConn) LocalAddr() net.Addr               { return &net.TCPAddr{} }
func (benchmarkNetConn) RemoteAddr() net.Addr              { return &net.TCPAddr{} }
func (benchmarkNetConn) SetDeadline(time.Time) error       { return nil }
func (benchmarkNetConn) SetReadDeadline(time.Time) error   { return nil }
func (benchmarkNetConn) SetWriteDeadline(time.Time) error  { return nil }

type benchmarkPacketConn struct{}

func (benchmarkPacketConn) ReadPacket(*buf.Buffer) (M.Socksaddr, error) {
	return M.Socksaddr{}, io.EOF
}
func (benchmarkPacketConn) WritePacket(*buf.Buffer, M.Socksaddr) error { return nil }
func (benchmarkPacketConn) Close() error                               { return nil }
func (benchmarkPacketConn) LocalAddr() net.Addr                        { return &net.UDPAddr{} }
func (benchmarkPacketConn) SetDeadline(time.Time) error                { return nil }
func (benchmarkPacketConn) SetReadDeadline(time.Time) error            { return nil }
func (benchmarkPacketConn) SetWriteDeadline(time.Time) error           { return nil }

var _ net.Conn = benchmarkNetConn{}
var _ N.PacketConn = benchmarkPacketConn{}
