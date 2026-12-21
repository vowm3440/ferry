package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
)

type exitProbeTransport func(*http.Request) (*http.Response, error)

func (f exitProbeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func exitProbeResponse(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestExitProbeFailureExplainsCauseWithoutEchoingSecrets(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{context.DeadlineExceeded, "超时"},
		{&net.DNSError{Err: "server misbehaving", Name: "hidden.example"}, "DNS 解析失败"},
		{syscall.ECONNREFUSED, "连接被拒绝"},
		{errors.New("connectex: No connection could be made because the target machine actively refused it"), "连接被拒绝"},
		{errors.New("write udp: message too long"), "路径 MTU"},
		{errors.New("authentication failed, status code: 401"), "鉴权失败"},
		{errors.New("x509: certificate signed by unknown authority"), "TLS 证书校验失败"},
		{errors.New("timeout: no recent network activity"), "超时"},
		{errors.New("remote error: tls: handshake failure"), "TLS 握手失败"},
		{errors.New("unrecognized error with secret"), "请确认节点连通性"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			h := New()
			client := &http.Client{Transport: exitProbeTransport(func(r *http.Request) (*http.Response, error) {
				return nil, fmt.Errorf("https://hidden.example/?token=secret password=secret: %w", tc.cause)
			})}
			_, err := h.probeExit(t.Context(), client, "secret-node")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected error %v", err)
			}
			entries := h.logs.snapshot(0, 10)
			if len(entries) != 1 || entries[0].Level != "warn" {
				t.Fatalf("unexpected logs %+v", entries)
			}
			message := entries[0].Message
			if !strings.Contains(message, "ipwho.is") || !strings.Contains(message, "ip.sb") || !strings.Contains(message, tc.want) {
				t.Errorf("missing endpoint detail: %q", message)
			}
			for _, unsafe := range []string{"hidden.example", "secret", "password", "https://"} {
				if strings.Contains(message+err.Error(), unsafe) {
					t.Errorf("unsafe diagnostic for %s", unsafe)
				}
			}
		})
	}
}

func TestExitProbeFallbackSuccessOrCancellationIsQuiet(t *testing.T) {
	h := New()
	client := &http.Client{Transport: exitProbeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ipwho.is" {
			return nil, errors.New("tls: handshake failure")
		}
		return exitProbeResponse(http.StatusOK, "{\"ip\":\"192.0.2.45\"}")
	})}
	info, err := h.probeExit(t.Context(), client, "node")
	if err != nil || info.IP != "192.0.2.45" || info.Source != "ip.sb" {
		t.Fatalf("unexpected fallback: %+v, %v", info, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = h.probeExit(ctx, client, "node"); !errors.Is(err, errCanceled) {
		t.Fatalf("canceled probe: %v", err)
	}
	if entries := h.logs.snapshot(0, 10); len(entries) != 0 {
		t.Fatalf("unnecessary warnings: %+v", entries)
	}
}

func TestExitProbePreservesFirstSpecificCause(t *testing.T) {
	h := New()
	client := &http.Client{Transport: exitProbeTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ipwho.is" {
			return nil, errors.New("auth failed")
		}
		return exitProbeResponse(http.StatusServiceUnavailable, "unavailable")
	})}
	_, err := h.probeExit(t.Context(), client, "node")
	if err == nil || !strings.Contains(err.Error(), "鉴权失败") {
		t.Fatalf("lost first cause: %v", err)
	}
	entries := h.logs.snapshot(0, 10)
	if len(entries) != 1 || !strings.Contains(entries[0].Message, "HTTP 503") {
		t.Fatalf("missing status: %+v", entries)
	}
}
