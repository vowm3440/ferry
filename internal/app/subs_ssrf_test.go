package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"ferry/internal/ipc"
)

func TestSEC2SubscriptionRedirectBlocksPublicToPrivateOrLoopback(t *testing.T) {
	origin, _ := http.NewRequest(http.MethodGet, "https://airport.example.com/sub", nil)
	httpOrigin, _ := http.NewRequest(http.MethodGet, "http://airport.example.com/sub", nil)
	blockedTargets := []string{
		"https://127.0.0.1:8080/secret",
		"https://localhost/secret",
		"https://api.localhost/secret",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.5/internal",
		"https://172.16.0.1/internal",
		"https://192.168.1.1/admin",
		"https://100.64.0.1/cgnat",
		"https://[::1]/secret",
	}
	for _, target := range blockedTargets {
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		if err := subscriptionRedirect(req, []*http.Request{origin}); err == nil {
			t.Fatalf("expected HTTPS public redirect to %s to be blocked", target)
		}
		httpTarget := "http://" + target[len("https://"):]
		reqHTTP, _ := http.NewRequest(http.MethodGet, httpTarget, nil)
		if err := subscriptionRedirect(reqHTTP, []*http.Request{httpOrigin}); err == nil {
			t.Fatalf("expected HTTP public redirect to %s to be blocked", httpTarget)
		}
	}

	// Redirecting from public host to another public host stays allowed.
	pubReq, _ := http.NewRequest(http.MethodGet, "https://cdn.example.net/sub", nil)
	if err := subscriptionRedirect(pubReq, []*http.Request{origin}); err != nil {
		t.Fatalf("expected public-to-public redirect to succeed, got: %v", err)
	}

	// Redirecting within an explicitly local subscription origin stays allowed.
	localOrigin, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3001/sub", nil)
	localTarget, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3001/v2/sub", nil)
	if err := subscriptionRedirect(localTarget, []*http.Request{localOrigin}); err != nil {
		t.Fatalf("expected explicit local-to-local redirect to succeed, got: %v", err)
	}
}

func TestNEWP01SubscriptionFirstHopAndProxyBlockNonPublicDNS(t *testing.T) {
	origLookup := lookupSubHostIPsFn
	t.Cleanup(func() { lookupSubHostIPsFn = origLookup })
	lookupSubHostIPsFn = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "rebind.sub.example":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "lan.sub.example":
			return []netip.Addr{netip.MustParseAddr("192.168.1.10")}, nil
		default:
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}
	}

	proxyHit := false
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer proxySrv.Close()

	if _, _, err := fetchSubscriptionWithOptions(context.Background(), "https://rebind.sub.example/sub", "Ferry/0.5.1", proxySrv.URL, ""); err == nil {
		t.Fatal("expected subscription proxy fetch to block host resolving to 127.0.0.1")
	}
	if proxyHit {
		t.Fatal("local proxy must not be hit when subscription host resolves to loopback")
	}

	// Verify first-hop direct transport Control blocks non-public IP for publicOrigin even without redirect.
	tr := subscriptionTransport(true, nil)
	if _, err := tr.DialContext(context.Background(), "tcp", "127.0.0.1:80"); err == nil {
		t.Fatal("expected direct first-hop DialContext for publicOrigin to block 127.0.0.1")
	}

	// Direct mode must not return a local proxy URL.
	sess := NewSession(&remoteFixture{state: ipc.State{Status: "running"}})
	sess.config.Mode = "direct"
	sess.config.Inbound.MixedPort = 7890
	if got := sess.runningProxyURL(context.Background()); got != "" {
		t.Fatalf("expected empty proxy URL in direct mode, got %q", got)
	}
}

func TestNEWP01EnvProxyStillBlocksNonPublicDNS(t *testing.T) {
	origLookup := lookupSubHostIPsFn
	t.Cleanup(func() { lookupSubHostIPsFn = origLookup })
	lookupSubHostIPsFn = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "envrebind.sub.example":
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		case "envlan.sub.example":
			return []netip.Addr{netip.MustParseAddr("192.168.1.5")}, nil
		default:
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		}
	}

	proxyHit := false
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer proxySrv.Close()

	t.Setenv("HTTPS_PROXY", proxySrv.URL)
	t.Setenv("HTTP_PROXY", proxySrv.URL)
	t.Setenv("NO_PROXY", "")

	for _, target := range []string{"https://envrebind.sub.example/sub", "http://envlan.sub.example/sub"} {
		if _, _, err := fetchSubscription(context.Background(), target, "Ferry/0.5.1"); err == nil {
			t.Fatalf("expected env proxy fetch of %s to be blocked by SSRF DNS guard", target)
		}
	}
	if proxyHit {
		t.Fatal("env HTTP_PROXY must never be contacted for public host resolving to loopback/LAN")
	}
}
