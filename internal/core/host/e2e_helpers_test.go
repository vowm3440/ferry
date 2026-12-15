//go:build with_quic && with_clash_api && with_utls

package host

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ferry/internal/convert"
	"ferry/internal/spec"
)

type e2eCert struct {
	certPath  string
	keyPath   string
	pinSHA256 string
}

func generateE2ECert(t *testing.T) e2eCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return writeE2ECertFiles(t, key, der)
}

func writeE2ECertFiles(t *testing.T, key *ecdsa.PrivateKey, der []byte) e2eCert {
	t.Helper()
	dir := t.TempDir()
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(der)
	return e2eCert{certPath: certPath, keyPath: keyPath, pinSHA256: hex.EncodeToString(sum[:])}
}

func startTCPEchoServer(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "tcp-ok:"+r.URL.Path)
	}))
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, &hits
}

func startUDPEchoServer(t *testing.T) (*net.UDPAddr, *atomic.Int64) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int64
	var closed atomic.Bool
	t.Cleanup(func() {
		closed.Store(true)
		_ = conn.Close()
	})
	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, addr, err := conn.ReadFromUDP(buf)
			if err != nil {
				if closed.Load() {
					return
				}
				continue
			}
			hits.Add(1)
			reply := append([]byte("udp-ok:"), buf[:n]...)
			_, _ = conn.WriteToUDP(reply, addr)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr), &hits
}

type hopRelay struct {
	relay     *net.UDPConn
	mu        sync.Mutex
	activeHop *net.UDPConn
}

func (r *hopRelay) setHop(hop *net.UDPConn) {
	r.mu.Lock()
	r.activeHop = hop
	r.mu.Unlock()
}

func (r *hopRelay) currentHop() *net.UDPConn {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.activeHop
}

type udpHopForwarder struct {
	target    *net.UDPAddr
	basePort  int
	hops      []*net.UDPConn
	mu        sync.Mutex
	relays    map[string]*hopRelay
	seenPorts map[int]int
	closed    atomic.Bool
}

func startUDPHopForwarder(t *testing.T, target *net.UDPAddr, count int) *udpHopForwarder {
	t.Helper()
	base, conns, err := reserveContiguousUDP(count)
	if err != nil {
		t.Fatal(err)
	}
	fwd := &udpHopForwarder{
		target:    target,
		basePort:  base,
		hops:      conns,
		relays:    make(map[string]*hopRelay),
		seenPorts: make(map[int]int),
	}
	t.Cleanup(fwd.Close)
	for i, c := range conns {
		go fwd.serveHop(base+i, c)
	}
	return fwd
}

func reserveContiguousUDP(count int) (int, []*net.UDPConn, error) {
	const minPort, maxPort = 22000, 44000
	base := minPort + mrand.IntN(maxPort-minPort-count)
	for range 300 {
		conns := make([]*net.UDPConn, 0, count)
		ok := true
		for i := range count {
			c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: base + i})
			if err != nil {
				for _, opened := range conns {
					_ = opened.Close()
				}
				ok = false
				break
			}
			conns = append(conns, c)
		}
		if ok {
			return base, conns, nil
		}
		base += count + 17
		if base+count > maxPort {
			base = minPort
		}
	}
	return 0, nil, fmt.Errorf("failed to reserve %d contiguous UDP ports", count)
}

func (f *udpHopForwarder) RangeString() string {
	return fmt.Sprintf("%d-%d", f.basePort, f.basePort+len(f.hops)-1)
}

func (f *udpHopForwarder) SeenPorts() map[int]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.seenPorts)
}

func (f *udpHopForwarder) Close() {
	if !f.closed.CompareAndSwap(false, true) {
		return
	}
	for _, c := range f.hops {
		_ = c.Close()
	}
	f.mu.Lock()
	for _, entry := range f.relays {
		_ = entry.relay.Close()
	}
	f.mu.Unlock()
}

func (f *udpHopForwarder) serveHop(port int, hop *net.UDPConn) {
	buf := make([]byte, 64*1024)
	for {
		n, client, err := hop.ReadFromUDP(buf)
		if err != nil {
			if f.closed.Load() {
				return
			}
			continue
		}
		f.mu.Lock()
		f.seenPorts[port]++
		f.mu.Unlock()
		entry, err := f.getOrCreateRelay(client, hop)
		if err != nil {
			continue
		}
		_, _ = entry.relay.Write(buf[:n])
	}
}

func (f *udpHopForwarder) getOrCreateRelay(client *net.UDPAddr, hop *net.UDPConn) (*hopRelay, error) {
	key := client.String()
	f.mu.Lock()
	if existing, ok := f.relays[key]; ok {
		f.mu.Unlock()
		existing.setHop(hop)
		return existing, nil
	}
	f.mu.Unlock()
	relayConn, err := net.DialUDP("udp4", nil, f.target)
	if err != nil {
		return nil, err
	}
	entry := &hopRelay{relay: relayConn, activeHop: hop}
	f.mu.Lock()
	if existing, ok := f.relays[key]; ok {
		f.mu.Unlock()
		_ = relayConn.Close()
		existing.setHop(hop)
		return existing, nil
	}
	if f.closed.Load() {
		f.mu.Unlock()
		_ = relayConn.Close()
		return nil, net.ErrClosed
	}
	f.relays[key] = entry
	f.mu.Unlock()
	go f.pumpRelay(client, entry)
	return entry, nil
}

func (f *udpHopForwarder) pumpRelay(client *net.UDPAddr, entry *hopRelay) {
	buf := make([]byte, 64*1024)
	for {
		n, err := entry.relay.Read(buf)
		if err != nil {
			if f.closed.Load() {
				return
			}
			continue
		}
		hop := entry.currentHop()
		_, _ = hop.WriteToUDP(buf[:n], client)
	}
}

func e2eMixedPort(t *testing.T) uint16 {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	return port
}

func e2eFreeUDPPort(t *testing.T) int {
	t.Helper()
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := c.LocalAddr().(*net.UDPAddr).Port
	_ = c.Close()
	return port
}

func importSingleNode(t *testing.T, link string) spec.Node {
	t.Helper()
	res, err := convert.ParseText(link)
	if err != nil || len(res.Nodes) != 1 || len(res.Skipped) != 0 {
		t.Fatalf("convert.ParseText(%q): err=%v nodes=%d skipped=%+v", link, err, len(res.Nodes), res.Skipped)
	}
	return res.Nodes[0]
}

func startFerryHost(t *testing.T, node spec.Node, omhy spec.XrayBridgeConfig, serviceMode bool) (*Host, uint16) {
	t.Helper()
	s := spec.Default()
	s.Mode = "global"
	s.Inbound.MixedPort = e2eMixedPort(t)
	s.Nodes = []spec.Node{node}
	s.OMHYBridge = omhy
	h := New()
	h.serviceMode = serviceMode
	h.state.ServiceMode = serviceMode
	t.Cleanup(func() {
		if t.Failed() {
			for _, entry := range h.logs.snapshot(0, 100) {
				t.Logf("ferry-log [%s] %s", entry.Level, entry.Message)
			}
		}
		_ = h.Stop(context.Background())
	})
	if err := h.Start(t.Context(), s); err != nil {
		t.Fatalf("host.Start failed (serviceMode=%v): %v", serviceMode, err)
	}
	return h, s.Inbound.MixedPort
}

func tryHTTPProxyEcho(mixedPort uint16, originURL, path string) error {
	proxyURL, err := url.Parse("http://127.0.0.1:" + strconv.Itoa(int(mixedPort)))
	if err != nil {
		return err
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 6 * time.Second}
	resp, err := client.Get(originURL + path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	want := "tcp-ok:" + path
	if resp.StatusCode != http.StatusOK || string(body) != want {
		return fmt.Errorf("unexpected HTTP echo: status=%d body=%q want=%q", resp.StatusCode, string(body), want)
	}
	return nil
}

func assertHTTPProxyEcho(t *testing.T, mixedPort uint16, originURL, path string) {
	t.Helper()
	if err := tryHTTPProxyEcho(mixedPort, originURL, path); err != nil {
		t.Fatalf("TCP HTTP proxy echo failed: %v", err)
	}
}

func assertSOCKS5UDPEcho(t *testing.T, mixedPort uint16, target *net.UDPAddr, payload string) {
	t.Helper()
	ctrl, relay, err := socks5UDPAssociate(mixedPort)
	if err != nil {
		t.Fatalf("SOCKS5 UDP ASSOCIATE failed: %v", err)
	}
	defer ctrl.Close()
	udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()
	_ = udpConn.SetDeadline(time.Now().Add(6 * time.Second))
	if _, err := udpConn.WriteToUDP(encodeSOCKS5UDP(target, []byte(payload)), relay); err != nil {
		t.Fatalf("SOCKS5 UDP send failed: %v", err)
	}
	buf := make([]byte, 4096)
	n, _, err := udpConn.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("SOCKS5 UDP recv failed: %v", err)
	}
	got, err := decodeSOCKS5UDP(buf[:n])
	if err != nil {
		t.Fatalf("SOCKS5 UDP decode failed: %v", err)
	}
	want := "udp-ok:" + payload
	if string(got) != want {
		t.Fatalf("SOCKS5 UDP payload=%q, want %q", string(got), want)
	}
}

func socks5UDPAssociate(mixedPort uint16) (net.Conn, *net.UDPAddr, error) {
	ctrl, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(mixedPort))), 4*time.Second)
	if err != nil {
		return nil, nil, err
	}
	_ = ctrl.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := ctrl.Write([]byte{5, 1, 0}); err != nil {
		ctrl.Close()
		return nil, nil, err
	}
	var method [2]byte
	if _, err := io.ReadFull(ctrl, method[:]); err != nil || method != [2]byte{5, 0} {
		ctrl.Close()
		return nil, nil, fmt.Errorf("greeting failed: %v %v", method, err)
	}
	if _, err := ctrl.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		ctrl.Close()
		return nil, nil, err
	}
	var hdr [3]byte
	if _, err := io.ReadFull(ctrl, hdr[:]); err != nil || hdr[0] != 5 || hdr[1] != 0 {
		ctrl.Close()
		return nil, nil, fmt.Errorf("UDP ASSOCIATE rejected: %v %v", hdr, err)
	}
	host, port, err := readSOCKS5Addr(ctrl)
	if err != nil {
		ctrl.Close()
		return nil, nil, err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	_ = ctrl.SetDeadline(time.Time{})
	return ctrl, &net.UDPAddr{IP: net.ParseIP(host), Port: int(port)}, nil
}

func readSOCKS5Addr(r io.Reader) (string, uint16, error) {
	var atyp [1]byte
	if _, err := io.ReadFull(r, atyp[:]); err != nil {
		return "", 0, err
	}
	var host string
	switch atyp[0] {
	case 1:
		var ip [4]byte
		if _, err := io.ReadFull(r, ip[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(ip[:]).String()
	case 3:
		var n [1]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return "", 0, err
		}
		name := make([]byte, n[0])
		if _, err := io.ReadFull(r, name); err != nil {
			return "", 0, err
		}
		host = string(name)
	case 4:
		var ip [16]byte
		if _, err := io.ReadFull(r, ip[:]); err != nil {
			return "", 0, err
		}
		host = net.IP(ip[:]).String()
	default:
		return "", 0, fmt.Errorf("unsupported SOCKS5 ATYP %d", atyp[0])
	}
	var p [2]byte
	if _, err := io.ReadFull(r, p[:]); err != nil {
		return "", 0, err
	}
	return host, binary.BigEndian.Uint16(p[:]), nil
}

func encodeSOCKS5UDP(target *net.UDPAddr, payload []byte) []byte {
	ip4 := target.IP.To4()
	pkt := make([]byte, 10+len(payload))
	pkt[3] = 1
	copy(pkt[4:8], ip4)
	binary.BigEndian.PutUint16(pkt[8:10], uint16(target.Port))
	copy(pkt[10:], payload)
	return pkt
}

func decodeSOCKS5UDP(pkt []byte) ([]byte, error) {
	if len(pkt) < 10 || pkt[0] != 0 || pkt[1] != 0 || pkt[2] != 0 {
		return nil, errors.New("malformed SOCKS5 UDP packet")
	}
	switch pkt[3] {
	case 1:
		return pkt[10:], nil
	case 4:
		if len(pkt) < 22 {
			return nil, errors.New("short IPv6 SOCKS5 UDP packet")
		}
		return pkt[22:], nil
	case 3:
		n := int(pkt[4])
		if len(pkt) < 7+n {
			return nil, errors.New("short domain SOCKS5 UDP packet")
		}
		return pkt[7+n:], nil
	default:
		return nil, fmt.Errorf("unknown SOCKS5 UDP ATYP %d", pkt[3])
	}
}

func assertLivePortHopping(t *testing.T, fwd *udpHopForwarder, mixedPort uint16, originURL string, udpTarget *net.UDPAddr) {
	t.Helper()
	deadline := time.Now().Add(22 * time.Second)
	for i := 1; time.Now().Before(deadline); i++ {
		if err := tryHTTPProxyEcho(mixedPort, originURL, fmt.Sprintf("/hop-%d", i)); err != nil {
			t.Fatalf("TCP HTTP failed during port hopping (iter %d): %v", i, err)
		}
		if seen := fwd.SeenPorts(); len(seen) >= 2 {
			t.Logf("live UDP port hopping confirmed across %d distinct ports: %v", len(seen), seen)
			assertHTTPProxyEcho(t, mixedPort, originURL, "/post-hop-tcp")
			assertSOCKS5UDPEcho(t, mixedPort, udpTarget, "post-hop-udp")
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatalf("expected live port hopping across >= 2 ports, only saw: %v", fwd.SeenPorts())
}
