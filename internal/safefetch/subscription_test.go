package safefetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureEndpoint(t *testing.T, server *httptest.Server, lookup LookupFunc) Endpoint {
	t.Helper()
	return Endpoint{Lookup: lookup, Dial: func(ctx context.Context, n, addr string) (net.Conn, error) {
		if addr != "93.184.216.34:80" && addr != "93.184.216.34:443" {
			return nil, fmt.Errorf("unexpected destination %q", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, n, server.Listener.Addr().String())
	}}
}

func fixtureLookup(_ context.Context, _ string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
}

func TestFetchPinsDNSAndPreservesOrigin(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	var seen atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("User-Agent") != "fixture-agent" || r.Header.Get("Referer") != "" {
			t.Errorf("unexpected request method or headers")
		}
		switch r.Host {
		case "source.invalid":
			http.Redirect(w, r, "http://cdn.invalid/feed", 302)
		case "cdn.invalid":
			w.Header().Set("Subscription-Userinfo", "total=8")
			fmt.Fprint(w, "feed")
		default:
			t.Errorf("lost origin host: %q", r.Host)
		}
	}))
	defer server.Close()
	e := fixtureEndpoint(t, server, func(ctx context.Context, host string) ([]netip.Addr, error) {
		seen.Add(1)
		return fixtureLookup(ctx, host)
	})
	body, h, err := e.Fetch(context.Background(), "http://source.invalid/feed?token=PRIVATE", "fixture-agent", false)
	if err != nil || string(body) != "feed" || seen.Load() != 2 || h.Get("Subscription-Userinfo") != "total=8" {
		t.Fatalf("invalid bound download: %v lookups=%d", err, seen.Load())
	}
}

func TestChangedOrMixedAnswersRejectedBeforeDial(t *testing.T) {
	var hits, queries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/second", 302)
	}))
	defer server.Close()
	e := fixtureEndpoint(t, server, func(ctx context.Context, h string) ([]netip.Addr, error) {
		if queries.Add(1) == 1 {
			return fixtureLookup(ctx, h)
		}
		return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("198.18.0.1")}, nil
	})
	_, _, err := e.Fetch(context.Background(), "http://fixture.invalid/first", "", false)
	if !errors.Is(err, ErrPolicy) || hits.Load() != 1 || queries.Load() != 2 {
		t.Fatalf("redirect did not validate the whole answer set: %v hits=%d", err, hits.Load())
	}
}

func TestTLSUsesOriginalSNIAndCertificateErrorsStopFallback(t *testing.T) {
	names := make(chan string, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unverified origin read") }))
	server.TLS = &tls.Config{GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		names <- hello.ServerName
		return nil, nil
	}}
	server.StartTLS()
	defer server.Close()
	e := fixtureEndpoint(t, server, fixtureLookup)
	_, _, err := e.Fetch(context.Background(), "https://cert-fixture.invalid/feed?token=PRIVATE", "", false)
	if err == nil || !errors.Is(err, ErrPolicy) || errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("expected sanitized, terminal certificate failure: %v", err)
	}
	select {
	case s := <-names:
		if s != "cert-fixture.invalid" {
			t.Fatalf("wrong TLS SNI %q", s)
		}
	default:
		t.Fatal("missing TLS handshake")
	}
}

func TestRedirectLimitAllowsFiveAndRejectsSix(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		if hops > 0 {
			http.Redirect(w, r, "/"+strconv.Itoa(hops-1), 302)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	defer server.Close()
	e := fixtureEndpoint(t, server, fixtureLookup)
	body, _, err := e.Fetch(context.Background(), "http://fixture.invalid/5", "", false)
	if err != nil || string(body) != "ok" {
		t.Fatalf("fifth redirect rejected: %v", err)
	}
	_, _, err = e.Fetch(context.Background(), "http://fixture.invalid/6", "", false)
	if !errors.Is(err, ErrPolicy) {
		t.Fatal("sixth redirect accepted")
	}
}

func TestPublicAddressPolicyIncludesMappedAndSyntheticRanges(t *testing.T) {
	for _, raw := range []string{"0.1.2.3", "127.0.0.1", "100.64.0.1", "192.168.5.1", "169.254.169.254", "198.19.1.1", "224.1.1.1", "240.1.1.1", "::", "::ffff:127.0.0.1", "fd00::1", "fe80::2", "ff02::1", "64:ff9b::7f00:1", "2002:7f00:1::"} {
		if PublicIP(netip.MustParseAddr(raw)) {
			t.Errorf("accepted reserved %s", raw)
		}
	}
	for _, raw := range []string{"8.8.8.8", "2606:4700:4700::1111", "::ffff:8.8.8.8"} {
		if !PublicIP(netip.MustParseAddr(raw)) {
			t.Errorf("rejected public %s", raw)
		}
	}
}

func TestVerifiedOriginBodyTimeoutIsAvailability(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	e := fixtureEndpoint(t, server, fixtureLookup)
	body, _, err := e.Fetch(ctx, "http://fixture.invalid/feed", "fixture", false)
	if len(body) != 0 || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("timed-out response was not classified as unavailable: %v", err)
	}
}
