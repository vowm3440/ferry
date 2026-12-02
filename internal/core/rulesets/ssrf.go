package rulesets

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"syscall"
	"time"
)

var (
	cgnatPrefix        = netip.MustParsePrefix("100.64.0.0/10")
	errSSRFBlocked     = errors.New("rule-set download blocked non-public address")
	lookupPublicNetIPs = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
)

func isBlockedDialIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	unmapped := addr.Unmap()
	return unmapped.IsLoopback() ||
		unmapped.IsPrivate() ||
		unmapped.IsLinkLocalUnicast() ||
		unmapped.IsLinkLocalMulticast() ||
		unmapped.IsMulticast() ||
		unmapped.IsUnspecified() ||
		cgnatPrefix.Contains(unmapped)
}

func isUnsafeHostLiteral(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return isBlockedDialIP(ip)
	}
	return false
}

func safeDialControl(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || isBlockedDialIP(ap.Addr()) {
		return errSSRFBlocked
	}
	return nil
}

func verifyPublicHostForProxy(ctx context.Context, host string) error {
	if isUnsafeHostLiteral(host) {
		return errSSRFBlocked
	}
	if ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimSpace(host), ".")); err == nil {
		if isBlockedDialIP(ip) {
			return errSSRFBlocked
		}
		return nil
	}
	resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	addrs, err := lookupPublicNetIPs(resolveCtx, host)
	if err != nil {
		return errors.New("cannot verify rule-set host public address for proxy fetch")
	}
	if len(addrs) == 0 {
		return errSSRFBlocked
	}
	for _, addr := range addrs {
		if isBlockedDialIP(addr) {
			return errSSRFBlocked
		}
	}
	return nil
}

func safeDownloadTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control:   safeDialControl,
	}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       30 * time.Second,
	}
}
