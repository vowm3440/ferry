package safefetch

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/miekg/dns"
)

var ErrResolver = errors.New("需要可验证的公网加密 DNS（HTTPS 或 TLS），域名服务器还需要配置公网加密 DNS 引导地址")

type encryptedResolver struct {
	url  *url.URL
	dial DialFunc
}

// The selected leaf carries both origin traffic and DNS. For a named
// resolver, only its name is sent to the configured numeric bootstrap.
func RemoteEndpoint(remote, bootstrap string, dial DialFunc) (Endpoint, error) {
	u, err := resolverURL(remote)
	if err != nil || dial == nil {
		return Endpoint{}, ErrResolver
	}
	serverPath := Endpoint{Dial: dial}
	if _, err := netip.ParseAddr(u.Hostname()); err != nil {
		b, err := resolverURL(bootstrap)
		if err != nil {
			return Endpoint{}, ErrResolver
		}
		if _, err = netip.ParseAddr(b.Hostname()); err != nil {
			return Endpoint{}, ErrResolver
		}
		bootstrapResolver := encryptedResolver{b, serverPath.DialPublic}
		serverPath.Lookup = bootstrapResolver.lookup
	}
	resolver := encryptedResolver{u, serverPath.DialPublic}
	return Endpoint{Lookup: resolver.lookup, Dial: dial}, nil
}

func resolverURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery ||
		(u.Scheme != "https" && u.Scheme != "tls") || !PublicHost(u.Hostname()) {
		return nil, ErrResolver
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.ParseUint(p, 10, 16); err != nil || n == 0 {
			return nil, ErrResolver
		}
	}
	if u.Scheme == "tls" && u.Path != "" {
		return nil, ErrResolver
	}
	if u.Scheme == "https" && u.Path == "" {
		u.Path = "/dns-query"
	}
	return u, nil
}

func (r encryptedResolver) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tr := pinnedTransport{dial: r.dial, maxHeaders: 16 << 10}
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var ips []netip.Addr
	for _, qtype := range []uint16{dns.TypeA, dns.TypeAAAA} {
		query := new(dns.Msg)
		query.SetQuestion(dns.Fqdn(host), qtype)
		var resp *dns.Msg
		var err error
		if r.url.Scheme == "tls" {
			resp, err = r.queryTLS(ctx, query)
		} else {
			resp, err = r.queryHTTPS(ctx, client, query)
		}
		if err != nil {
			return nil, err
		}
		addrs, err := answerAddresses(query, resp)
		if err != nil {
			return nil, err
		}
		ips = append(ips, addrs...)
	}
	return ips, nil
}

func (r encryptedResolver) queryHTTPS(ctx context.Context, client *http.Client, q *dns.Msg) (*dns.Msg, error) {
	q.Id = 0 // RFC 8484 section 4.1.
	wire, err := q.Pack()
	if err != nil {
		return nil, ErrPolicy
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url.String(), bytes.NewReader(wire))
	if err != nil {
		return nil, ErrPolicy
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := client.Do(req)
	if err != nil {
		return nil, transportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, statusError(resp.StatusCode)
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if media != "application/dns-message" {
		return nil, ErrPolicy
	}
	wire, err = io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, transportError(err)
	}
	answer := new(dns.Msg)
	if len(wire) > 65535 || answer.Unpack(wire) != nil {
		return nil, ErrPolicy
	}
	return answer, nil
}

func (r encryptedResolver) queryTLS(ctx context.Context, q *dns.Msg) (*dns.Msg, error) {
	port := r.url.Port()
	if port == "" {
		port = "853"
	}
	conn, err := r.dial(ctx, "tcp", net.JoinHostPort(r.url.Hostname(), port))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	secure := tls.Client(conn, &tls.Config{ServerName: r.url.Hostname(), MinVersion: tls.VersionTLS12})
	if err := secure.HandshakeContext(ctx); err != nil {
		return nil, transportError(err)
	}
	stream := &dns.Conn{Conn: secure}
	if err := stream.WriteMsg(q); err != nil {
		return nil, transportError(err)
	}
	return stream.ReadMsg()
}

func answerAddresses(q, resp *dns.Msg) ([]netip.Addr, error) {
	if resp == nil || !resp.Response || resp.Truncated || resp.Id != q.Id || len(resp.Question) != 1 ||
		resp.Question[0].Qclass != dns.ClassINET || resp.Question[0].Qtype != q.Question[0].Qtype ||
		!strings.EqualFold(resp.Question[0].Name, q.Question[0].Name) {
		return nil, ErrPolicy
	}
	if resp.Rcode == dns.RcodeServerFailure {
		return nil, ErrUnavailable
	}
	if resp.Rcode != dns.RcodeSuccess {
		return nil, ErrPolicy
	}
	aliases := make(map[string]string)
	for _, rr := range resp.Answer {
		if c, ok := rr.(*dns.CNAME); ok {
			aliases[strings.ToLower(c.Hdr.Name)] = strings.ToLower(c.Target)
		}
	}
	name := strings.ToLower(q.Question[0].Name)
	for i := 0; aliases[name] != ""; i++ {
		if i >= 16 {
			return nil, ErrPolicy
		}
		name = aliases[name]
	}
	var ips []netip.Addr
	for _, rr := range resp.Answer {
		if !strings.EqualFold(rr.Header().Name, name) || rr.Header().Rrtype != q.Question[0].Qtype || rr.Header().Class != dns.ClassINET {
			continue
		}
		var ip net.IP
		switch record := rr.(type) {
		case *dns.A:
			ip = record.A
		case *dns.AAAA:
			ip = record.AAAA
		default:
			continue
		}
		a, ok := netip.AddrFromSlice(ip)
		if !ok || !PublicIP(a) {
			return nil, ErrPolicy
		}
		ips = append(ips, a.Unmap())
	}
	return ips, nil
}
