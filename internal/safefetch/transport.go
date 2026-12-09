package safefetch

import (
	"context"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// Open the single permitted connection synchronously under the request's
// lifetime. net/http normally detaches its asynchronous dials from that
// lifetime to reuse them for future requests. A revoked core lease cannot
// leave such a dial using the previous outbound.
type pinnedTransport struct {
	dial       DialFunc
	maxHeaders int64
}

func (t pinnedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	port := req.URL.Port()
	if port == "" {
		switch req.URL.Scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		default:
			return nil, ErrPolicy
		}
	}
	conn, err := t.dial(req.Context(), "tcp", net.JoinHostPort(req.URL.Hostname(), port))
	if err != nil {
		return nil, err
	}
	// Only this connection is handed to TLS/HTTP. Host and SNI still come
	// from the untouched origin URL, including for redirects and DNS requests.
	var claimed atomic.Bool
	transport := &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			if claimed.Swap(true) {
				return nil, ErrPolicy
			}
			return conn, nil
		},
		DisableKeepAlives: true, ForceAttemptHTTP2: true, MaxResponseHeaderBytes: t.maxHeaders,
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 15 * time.Second,
	}
	defer transport.CloseIdleConnections()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		_ = conn.Close()
	}
	return resp, err
}
