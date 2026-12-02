package rulesets

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"ferry/internal/spec"
)

func TestSEC2SafeDialBlocksNonPublicAddresses(t *testing.T) {
	blocked := []string{
		"127.0.0.1:443",
		"127.10.20.30:80",
		"169.254.169.254:80",
		"10.0.0.1:443",
		"172.16.0.1:443",
		"192.168.1.1:443",
		"100.64.0.1:443",
		"0.0.0.0:443",
		"224.0.0.1:443",
		"[::1]:443",
		"[fe80::1]:443",
		"[fc00::1]:443",
		"[::ffff:127.0.0.1]:443",
		"[::ffff:169.254.169.254]:80",
	}
	for _, addr := range blocked {
		if err := safeDialControl("tcp", addr, nil); err == nil {
			t.Fatalf("expected SSRF dial to %s to be blocked", addr)
		}
	}
	allowed := []string{"1.1.1.1:443", "8.8.8.8:443", "[2606:4700:4700::1111]:443"}
	for _, addr := range allowed {
		if err := safeDialControl("tcp", addr, nil); err != nil {
			t.Fatalf("expected public dial %s to be allowed, got: %v", addr, err)
		}
	}
	if !isBlockedDialIP(netip.Addr{}) {
		t.Fatal("invalid Addr must be blocked")
	}
}

func TestSEC2DefaultManagerBlocksLoopbackCustomRuleSet(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(fixtureSRS(t, "internal.local"))
	}))
	defer srv.Close()

	m := New(t.TempDir())
	if err := m.SyncCustom([]spec.RuleSet{{
		ID: "ssrf", Name: "SSRF", URL: srv.URL + "/evil.srs", UpdateHours: 24,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Update(context.Background(), "ssrf"); err == nil {
		t.Fatal("default rulesets.Manager must reject loopback custom rule-set URL")
	}
}

func TestSEC2CustomRedirectBlocksLocalhostAndMetadataIP(t *testing.T) {
	targets := []string{
		"https://127.0.0.1/a.srs",
		"https://localhost/a.srs",
		"https://sub.localhost/a.srs",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.1/a.srs",
		"https://[::1]/a.srs",
	}
	for _, target := range targets {
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		prev, _ := http.NewRequest(http.MethodGet, "https://cdn.example.com/a.srs", nil)
		if err := checkCustomRedirect(req, []*http.Request{prev}); err == nil {
			t.Fatalf("expected custom redirect to %s to be blocked", target)
		}
	}
}

func TestNEWP01ProxyFetchBlocksDNSRebindingToLoopbackOrPrivate(t *testing.T) {
	origLookup := lookupPublicNetIPs
	t.Cleanup(func() { lookupPublicNetIPs = origLookup })
	lookupPublicNetIPs = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "rebind.evil.com":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "meta.evil.com":
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		case "public.example.com":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		default:
			return nil, context.DeadlineExceeded
		}
	}

	proxyHit := false
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer proxySrv.Close()

	var port uint16
	if ap, err := netip.ParseAddrPort(proxySrv.Listener.Addr().String()); err == nil {
		port = ap.Port()
	}

	m := New(t.TempDir())
	m.SetLocalProxyPort(port)
	if _, err := m.fetch(context.Background(), "https://rebind.evil.com/evil.srs", true); err == nil {
		t.Fatal("expected DNS rebinding to 127.0.0.1 via local proxy to be blocked")
	}
	if proxyHit {
		t.Fatal("local proxy must never be contacted for custom rule-set resolving to loopback")
	}
	if err := verifyPublicHostForProxy(context.Background(), "meta.evil.com"); err == nil {
		t.Fatal("expected link-local metadata IP to be blocked")
	}
	if err := verifyPublicHostForProxy(context.Background(), "public.example.com"); err != nil {
		t.Fatalf("expected public host to pass proxy DNS check, got: %v", err)
	}
}

func TestNEWP01ProxyDialerEnforcesSSRFAndBypassesLocalMixedRouter(t *testing.T) {
	origLookup := lookupPublicNetIPs
	t.Cleanup(func() { lookupPublicNetIPs = origLookup })
	lookupPublicNetIPs = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "rebind.evil.com":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "public.example.com":
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		default:
			return nil, context.DeadlineExceeded
		}
	}

	dialCalled := false
	m := New(t.TempDir())
	m.SetProxyDialer(func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialCalled = true
		return nil, errors.New("stub proxy dial failed")
	})
	if _, err := m.fetch(context.Background(), "https://rebind.evil.com/evil.srs", true); err == nil {
		t.Fatal("expected DNS rebinding to 127.0.0.1 via proxy dialer to be blocked")
	}
	if dialCalled {
		t.Fatal("proxy dialer must not be invoked when host resolves to loopback")
	}
	// Public host invokes proxy dialer (not MixedPort).
	_, _ = m.fetch(context.Background(), "https://public.example.com/ok.srs", true)
	if !dialCalled {
		t.Fatal("expected SetProxyDialer to be invoked for verified public custom rule-set")
	}
}
