package safefetch

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// The test executable has its own in-memory CA pool. No system certificate
// store is modified, and every numerical dial maps to the fixture listener.
func TestSubscriptionThroughVerifiedRemoteDNS(t *testing.T) {
	if os.Getenv("FERRY_TEST_SUBSCRIPTION_CA") != "1" {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSubscriptionThroughVerifiedRemoteDNS$", "-test.timeout=20s")
		child.Env = append(os.Environ(), "FERRY_TEST_SUBSCRIPTION_CA=1", "GODEBUG=x509usefallbackroots=1")
		if log, err := child.CombinedOutput(); err != nil {
			t.Fatalf("isolated certificate fixture: %v\n%s", err, log)
		}
		return
	}
	f := &feedDNSFixture{t: t}
	server := httptest.NewUnstartedServer(f)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{fixtureCertificate(t)}}
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	dial := func(ctx context.Context, n, addr string) (net.Conn, error) {
		switch addr {
		case "9.9.9.9:443", "8.8.4.4:443", "93.184.216.34:443":
		default:
			t.Errorf("unbound destination %s", addr)
			return nil, ErrPolicy
		}
		return (&net.Dialer{}).DialContext(ctx, n, server.Listener.Addr().String())
	}
	e, err := RemoteEndpoint("https://resolver.invalid/custom", "https://9.9.9.9/bootstrap", dial)
	if err != nil {
		t.Fatal(err)
	}
	body, h, err := e.Fetch(t.Context(), "https://feed.invalid/profile?token=PRIVATE", "fixture-agent", false)
	if err != nil || !bytes.Equal(body, []byte{0, 1, 255}) || h.Get("Subscription-Userinfo") != "total=42" {
		t.Fatalf("full TLS download failed: %v", err)
	}
	f.mixed.Store(true)
	_, _, err = e.Fetch(t.Context(), "https://feed.invalid/profile?token=PRIVATE", "fixture-agent", false)
	if !errors.Is(err, ErrPolicy) || f.origins.Load() != 1 {
		t.Fatalf("mixed remote answers reached the origin or fallback: %v", err)
	}
}

func fixtureCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"resolver.invalid", "feed.invalid"},
		IPAddresses: []net.IP{net.ParseIP("9.9.9.9")}}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	x509.SetFallbackRoots(roots)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

type feedDNSFixture struct {
	t       *testing.T
	mixed   atomic.Bool
	origins atomic.Int32
}

func (f *feedDNSFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host == "feed.invalid" {
		f.origins.Add(1)
		if r.TLS.ServerName != r.Host || r.Method != "GET" || r.Header.Get("User-Agent") != "fixture-agent" || r.URL.RawQuery != "token=PRIVATE" {
			f.t.Error("origin name, method, query or user agent changed")
		}
		w.Header().Set("Subscription-Userinfo", "total=42")
		_, _ = w.Write([]byte{0, 1, 255})
		return
	}
	f.answerDNS(w, r)
}

func (f *feedDNSFixture) answerDNS(w http.ResponseWriter, r *http.Request) {
	wire, err := io.ReadAll(r.Body)
	var q dns.Msg
	if err != nil || q.Unpack(wire) != nil || len(q.Question) != 1 || r.Method != "POST" {
		f.t.Error("invalid DNS query")
		return
	}
	query := q.Question[0]
	a := new(dns.Msg)
	a.SetReply(&q)
	var record string
	switch r.Host {
	case "9.9.9.9":
		if r.URL.Path != "/bootstrap" || query.Name != "resolver.invalid." {
			f.t.Error("bootstrap received origin name")
		}
		if query.Qtype == dns.TypeA {
			record = "A 8.8.4.4"
		}
	case "resolver.invalid":
		if r.URL.Path != "/custom" || query.Name != "feed.invalid." || r.TLS.ServerName != r.Host {
			f.t.Error("wrong configured resolver")
		}
		if query.Qtype == dns.TypeA {
			record = "A 93.184.216.34"
		} else if f.mixed.Load() {
			record = "AAAA fd00::1"
		}
	default:
		f.t.Error("unexpected HTTP authority")
		return
	}
	if record != "" {
		rr, err := dns.NewRR(query.Name + " 60 IN " + record)
		if err != nil {
			f.t.Error(err)
			return
		}
		a.Answer = []dns.RR{rr}
	}
	wire, err = a.Pack()
	if err != nil {
		f.t.Error(err)
		return
	}
	w.Header().Set("Content-Type", "application/dns-message")
	_, _ = w.Write(wire)
}
