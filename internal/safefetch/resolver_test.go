package safefetch

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"

	"github.com/miekg/dns"
)

func TestResolverUsesOnlyConfiguredEncryptedEndpointAndBootstrap(t *testing.T) {
	for _, tc := range []struct{ remote, bootstrap, want string }{
		{"https://8.8.8.8:8443/resolve", "local", "8.8.8.8:8443"},
		{"tls://8.8.8.8", "local", "8.8.8.8:853"},
		{"https://resolver.example/resolve", "tls://9.9.9.9:8853", "9.9.9.9:8853"},
		{"tls://resolver.example", "https://1.1.1.1/resolve", "1.1.1.1:443"},
	} {
		var dialed string
		e, err := RemoteEndpoint(tc.remote, tc.bootstrap, func(_ context.Context, _ string, addr string) (net.Conn, error) {
			dialed = addr
			return nil, ErrPolicy
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.DialPublic(context.Background(), "tcp", "source.invalid:443")
		if !errors.Is(err, ErrPolicy) || dialed != tc.want {
			t.Fatalf("wrong resolver dial: %s want %s", dialed, tc.want)
		}
	}
	for _, tc := range [][2]string{
		{"local", ""}, {"udp://9.9.9.9", ""}, {"https://127.0.0.1", ""}, {"https://resolver.example", "local"},
		{"https://resolver.example", "https://other.example"}, {"https://resolver.example", "tls://198.18.0.1"},
	} {
		_, err := RemoteEndpoint(tc[0], tc[1], func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("unsafe resolver dial")
			return nil, nil
		})
		if !errors.Is(err, ErrResolver) || errors.Is(err, ErrUnavailable) {
			t.Fatalf("unsafe resolver was accepted: %v", err)
		}
	}
}

func TestEncryptedDNSAcceptsRealAnswersAndRejectsFakeIP(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q dns.Msg
		wire, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.Header.Get("Content-Type") != "application/dns-message" || q.Unpack(wire) != nil {
			t.Error("invalid DNS-over-HTTPS request")
			return
		}
		m := new(dns.Msg)
		m.SetReply(&q)
		rr, _ := dns.NewRR("fixture.invalid. 60 IN CNAME canonical.invalid.")
		m.Answer = append(m.Answer, rr)
		addr := "93.184.216.34"
		if q.Question[0].Name == "fake.invalid." {
			addr = "198.18.0.9"
			m.Answer = nil
		}
		name := "canonical.invalid."
		if m.Answer == nil {
			name = "fake.invalid."
		}
		rr, _ = dns.NewRR(name + " 60 IN A " + addr)
		m.Answer = append(m.Answer, rr)
		body, _ := m.Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(body)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	r := encryptedResolver{url: u}
	for _, host := range []string{"fixture.invalid.", "fake.invalid."} {
		q := new(dns.Msg)
		q.SetQuestion(host, dns.TypeA)
		resp, err := r.queryHTTPS(context.Background(), server.Client(), q)
		if err != nil {
			t.Fatal(err)
		}
		ips, err := answerAddresses(q, resp)
		if host == "fixture.invalid." && (err != nil || len(ips) != 1 || ips[0] != netip.MustParseAddr("93.184.216.34")) {
			t.Fatalf("invalid public DNS result: %v %v", ips, err)
		}
		if host == "fake.invalid." && !errors.Is(err, ErrPolicy) {
			t.Fatal("DNS synthetic range accepted")
		}
	}
}

func TestPublicSyntaxRejectsAmbiguousNumericAndScopedHosts(t *testing.T) {
	for _, raw := range []string{"http://127.1/", "http://2130706433/", "http://0x7f000001/", "https://[::ffff:8.8.8.8%25zone]/"} {
		if _, err := PublicSubscriptionURL(raw, "fixture"); err == nil {
			t.Fatalf("accepted ambiguous address: %s", raw)
		}
	}
	u, err := PublicSubscriptionURL("https://public.example/foo?token=x#name", "fixture")
	if err != nil || strings.Contains(u.String(), "#") {
		t.Fatal("valid origin was not normalized")
	}
}
