//go:build with_quic && with_clash_api && with_utls

package host

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"

	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	boxService "github.com/sagernet/sing-box/adapter/service"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/hysteria2"
	"github.com/sagernet/sing/common/json/badoption"
)

func hysteria2ServerContext(ctx context.Context) context.Context {
	inReg := inbound.NewRegistry()
	hysteria2.RegisterInbound(inReg)
	outReg := outbound.NewRegistry()
	direct.RegisterOutbound(outReg)
	dnsReg := dns.NewTransportRegistry()
	local.RegisterTransport(dnsReg)
	return box.Context(
		ctx,
		inReg,
		outReg,
		endpoint.NewRegistry(),
		dnsReg,
		boxService.NewRegistry(),
		certificate.NewRegistry(),
	)
}

func startSingBoxHysteria2Server(t *testing.T, cert e2eCert, password string, obfs *option.Hysteria2Obfs) *net.UDPAddr {
	t.Helper()
	port := e2eFreeUDPPort(t)
	listenAddr := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	opts := option.Options{
		Log: &option.LogOptions{Disabled: true},
		Inbounds: []option.Inbound{{
			Type: C.TypeHysteria2,
			Tag:  "hy2-in",
			Options: &option.Hysteria2InboundOptions{
				ListenOptions: option.ListenOptions{
					Listen:     &listenAddr,
					ListenPort: uint16(port),
				},
				Users: []option.Hysteria2User{{Name: "e2e", Password: password}},
				Obfs:  obfs,
				InboundTLSOptionsContainer: option.InboundTLSOptionsContainer{
					TLS: &option.InboundTLSOptions{
						Enabled:         true,
						ALPN:            badoption.Listable[string]{"h3"},
						CertificatePath: cert.certPath,
						KeyPath:         cert.keyPath,
					},
				},
			},
		}},
		Outbounds: []option.Outbound{{
			Type:    C.TypeDirect,
			Tag:     "direct",
			Options: &option.DirectOutboundOptions{},
		}},
		Route: &option.RouteOptions{Final: "direct"},
	}
	srv, err := box.New(box.Options{
		Context: hysteria2ServerContext(context.Background()),
		Options: opts,
	})
	if err != nil {
		t.Fatalf("sing-box Hysteria2 server init failed: %v", err)
	}
	if err := srv.Start(); err != nil {
		_ = srv.Close()
		t.Fatalf("sing-box Hysteria2 server start failed: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func TestHysteria2RealE2E(t *testing.T) {
	cert := generateE2ECert(t)
	tcpSrv, tcpHits := startTCPEchoServer(t)
	udpAddr, udpHits := startUDPEchoServer(t)

	t.Run("PortHoppingChromeParrotH3", func(t *testing.T) {
		runHysteria2PortHopping(t, cert, tcpSrv.URL, tcpHits, udpAddr, udpHits)
	})
	t.Run("SalamanderDisableChromeParrotAndPMTUD", func(t *testing.T) {
		runHysteria2Salamander(t, cert, tcpSrv.URL, tcpHits, udpAddr, udpHits)
	})
	t.Run("GeckoObfs", func(t *testing.T) {
		runHysteria2Gecko(t, cert, tcpSrv.URL, tcpHits, udpAddr, udpHits)
	})
}

func runHysteria2PortHopping(t *testing.T, cert e2eCert, originURL string, tcpHits *atomic.Int64, udpAddr *net.UDPAddr, udpHits *atomic.Int64) {
	srvAddr := startSingBoxHysteria2Server(t, cert, "hy2-test-pw", nil)
	fwd := startUDPHopForwarder(t, srvAddr, 6)
	link := fmt.Sprintf("hy2://hy2-test-pw@127.0.0.1:%d?mport=%s&hop_interval=5s&sni=127.0.0.1&alpn=h3&insecure=1", fwd.basePort, fwd.RangeString())
	node := importSingleNode(t, link)
	h, mixedPort := startFerryHost(t, node, spec.XrayBridgeConfig{}, false)

	beforeTCP, beforeUDP := tcpHits.Load(), udpHits.Load()
	assertHTTPProxyEcho(t, mixedPort, originURL, "/hy2-hop-init")
	assertSOCKS5UDPEcho(t, mixedPort, udpAddr, "hy2-hop-init")
	assertLivePortHopping(t, fwd, mixedPort, originURL, udpAddr)
	assertEchoAndSnapshot(t, h, tcpHits.Load()-beforeTCP, udpHits.Load()-beforeUDP)
}

func runHysteria2Salamander(t *testing.T, cert e2eCert, originURL string, tcpHits *atomic.Int64, udpAddr *net.UDPAddr, udpHits *atomic.Int64) {
	obfs := &option.Hysteria2Obfs{Type: "salamander", Password: "salamander-test-pw"}
	srvAddr := startSingBoxHysteria2Server(t, cert, "hy2-sal-pw", obfs)
	link := fmt.Sprintf("hy2://hy2-sal-pw@127.0.0.1:%d?obfs=salamander&obfs-password=salamander-test-pw&sni=127.0.0.1&alpn=h3&insecure=1&disable_chrome_parrot=true&disable_path_mtu_discovery=true", srvAddr.Port)
	node := importSingleNode(t, link)
	h, mixedPort := startFerryHost(t, node, spec.XrayBridgeConfig{}, false)

	beforeTCP, beforeUDP := tcpHits.Load(), udpHits.Load()
	assertHTTPProxyEcho(t, mixedPort, originURL, "/hy2-salamander")
	assertSOCKS5UDPEcho(t, mixedPort, udpAddr, "hy2-salamander")
	assertEchoAndSnapshot(t, h, tcpHits.Load()-beforeTCP, udpHits.Load()-beforeUDP)
}

func runHysteria2Gecko(t *testing.T, cert e2eCert, originURL string, tcpHits *atomic.Int64, udpAddr *net.UDPAddr, udpHits *atomic.Int64) {
	obfs := &option.Hysteria2Obfs{
		Type:         "gecko",
		Password:     "gecko-test-pw",
		GeckoOptions: option.Hysteria2ObfsGecko{MinPacketSize: 512, MaxPacketSize: 1200},
	}
	srvAddr := startSingBoxHysteria2Server(t, cert, "hy2-gecko-pw", obfs)
	link := fmt.Sprintf("hy2://hy2-gecko-pw@127.0.0.1:%d?obfs=gecko&obfs-password=gecko-test-pw&gecko-min-packet-size=512&gecko-max-packet-size=1200&sni=127.0.0.1&alpn=h3&insecure=1", srvAddr.Port)
	node := importSingleNode(t, link)
	h, mixedPort := startFerryHost(t, node, spec.XrayBridgeConfig{}, false)

	beforeTCP, beforeUDP := tcpHits.Load(), udpHits.Load()
	assertHTTPProxyEcho(t, mixedPort, originURL, "/hy2-gecko")
	assertSOCKS5UDPEcho(t, mixedPort, udpAddr, "hy2-gecko")
	assertEchoAndSnapshot(t, h, tcpHits.Load()-beforeTCP, udpHits.Load()-beforeUDP)
}

func assertEchoAndSnapshot(t *testing.T, h *Host, tcpDelta, udpDelta int64) {
	t.Helper()
	if tcpDelta <= 0 || udpDelta <= 0 {
		t.Fatalf("echo servers not reached: tcpDelta=%d udpDelta=%d", tcpDelta, udpDelta)
	}
	snap, err := h.Snapshot(t.Context())
	if err != nil || snap.TotalDown == 0 {
		t.Fatalf("expected non-zero proxy traffic snapshot: err=%v down=%d", err, snap.TotalDown)
	}
}
