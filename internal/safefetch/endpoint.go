package safefetch

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/net/idna"
)

type LookupFunc func(context.Context, string) ([]netip.Addr, error)
type DialFunc func(context.Context, string, string) (net.Conn, error)

// Endpoint keeps resolution and the numerical TCP dial on the same path.
type Endpoint struct {
	Lookup LookupFunc
	Dial   DialFunc
}

func DirectEndpoint() Endpoint {
	d := &net.Dialer{Timeout: 10 * time.Second}
	return Endpoint{Dial: d.DialContext, Lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
	}}
}

func (e Endpoint) addresses(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.TrimSuffix(host, ".")
	if !PublicHost(host) {
		return nil, ErrPolicy
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	host, err := idna.Lookup.ToASCII(host)
	if err != nil || e.Lookup == nil {
		return nil, ErrPolicy
	}
	ips, err := e.Lookup(ctx, host)
	if err != nil {
		return nil, transportError(err)
	}
	if len(ips) == 0 {
		return nil, ErrPolicy
	}
	for _, ip := range ips {
		if !PublicIP(ip) {
			return nil, ErrPolicy
		}
	}
	return ips, nil
}

func (e Endpoint) DialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	n, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || n == 0 || network != "tcp" || e.Dial == nil {
		return nil, ErrPolicy
	}
	ips, err := e.addresses(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		conn, dialErr := e.Dial(ctx, network, netip.AddrPortFrom(ip.Unmap(), uint16(n)).String())
		if dialErr == nil {
			return conn, nil
		}
		if err = transportError(dialErr); !errors.Is(err, ErrUnavailable) {
			return nil, err
		}
	}
	return nil, ErrUnavailable
}

// Unknown errors (including certificate and TLS negotiation failures) are
// terminal. Only recognized reachability failures permit another path.
func transportError(err error) error {
	var cert *tls.CertificateVerificationError
	if errors.Is(err, ErrPolicy) || errors.As(err, &cert) {
		return ErrPolicy
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	var ne net.Error
	if errors.Is(err, ErrUnavailable) || (errors.As(err, &ne) && ne.Timeout()) {
		return ErrUnavailable
	}
	for _, cause := range []error{syscall.ECONNREFUSED, syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.ECONNRESET, io.EOF} {
		if errors.Is(err, cause) {
			return ErrUnavailable
		}
	}
	return ErrPolicy
}
