package host

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"ferry/internal/spec"
)

func BenchmarkMixedProxyLoopback(b *testing.B) {
	payload := make([]byte, 64<<10)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}))
	b.Cleanup(origin.Close)
	upstream := mixedBenchmarkSOCKS(b)
	config := spec.Default()
	config.Mode = "global"
	config.Log.Level = "error"
	config.Inbound.MixedPort = mixedBenchmarkPort(b)
	config.Nodes = []spec.Node{{
		ID: "local", Tag: "local loopback",
		Outbound: json.RawMessage(fmt.Sprintf(`{"type":"socks","server":"127.0.0.1","server_port":%d}`, upstream)),
	}}
	h := New()
	if err := h.Start(context.Background(), config); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = h.Stop(context.Background()) })
	proxyAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(config.Inbound.MixedPort)))
	proxyURL, err := url.Parse("http://" + proxyAddr)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("tcp-connect", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			conn, err := net.Dial("tcp4", proxyAddr)
			if err != nil {
				b.Fatal(err)
			}
			_ = conn.Close()
		}
	})
	for _, keepAlive := range []bool{false, true} {
		name := "http-no-keepalive"
		if keepAlive {
			name = "http-keepalive"
		}
		b.Run(name, func(b *testing.B) {
			transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: !keepAlive}
			client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			b.Cleanup(transport.CloseIdleConnections)
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				response, err := client.Get(origin.URL)
				if err != nil {
					b.Fatal(err)
				}
				n, copyErr := io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
				if copyErr != nil || n != int64(len(payload)) {
					b.Fatalf("loopback response size=%d, err=%v", n, copyErr)
				}
			}
		})
	}
}

func mixedBenchmarkSOCKS(b *testing.B) int {
	b.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go serveMixedBenchmarkSOCKS(conn)
		}
	}()
	return listener.Addr().(*net.TCPAddr).Port
}

func serveMixedBenchmarkSOCKS(conn net.Conn) {
	defer conn.Close()
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil {
		return
	}
	methods := make([]byte, greeting[1])
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return
	}
	var request [4]byte
	if _, err := io.ReadFull(conn, request[:]); err != nil || request[1] != 1 {
		return
	}
	host, ok := readMixedBenchmarkSOCKSHost(conn, request[3])
	if !ok {
		return
	}
	var port [2]byte
	if _, err := io.ReadFull(conn, port[:]); err != nil {
		return
	}
	target, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port[:])))))
	if err != nil {
		return
	}
	defer target.Close()
	if _, err := conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
		return
	}
	go func() { _, _ = io.Copy(target, conn); _ = target.Close() }()
	_, _ = io.Copy(conn, target)
}

func readMixedBenchmarkSOCKSHost(conn net.Conn, atyp byte) (string, bool) {
	switch atyp {
	case 1:
		address := make([]byte, net.IPv4len)
		if _, err := io.ReadFull(conn, address); err != nil {
			return "", false
		}
		return net.IP(address).String(), true
	case 3:
		var size [1]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return "", false
		}
		address := make([]byte, size[0])
		if _, err := io.ReadFull(conn, address); err != nil {
			return "", false
		}
		return string(address), true
	default:
		return "", false
	}
}

func mixedBenchmarkPort(b *testing.B) uint16 {
	b.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	if err := listener.Close(); err != nil {
		b.Fatal(err)
	}
	return port
}
