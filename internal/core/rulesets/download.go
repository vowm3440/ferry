package rulesets

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxCompressed = 16 << 20

func downloadClient(supplied *http.Client, redirect func(*http.Request, []*http.Request) error) *http.Client {
	client := &http.Client{
		Timeout:       20 * time.Second,
		Transport:     safeDownloadTransport(),
		CheckRedirect: redirect,
	}
	if supplied != nil {
		if supplied.Transport != nil {
			client.Transport = supplied.Transport
		}
		if supplied.Timeout > 0 && supplied.Timeout < client.Timeout {
			client.Timeout = supplied.Timeout
		}
	}
	return client
}

func checkRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= 5 || request.URL.Scheme != "https" || request.URL.Host != "raw.githubusercontent.com" || request.URL.User != nil {
		return errors.New("rule-set redirect is not allowed")
	}
	stripRedirectHeaders(request)
	return nil
}

func checkCustomRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= 5 || request.URL.Scheme != "https" || request.URL.Hostname() == "" || request.URL.User != nil {
		return errors.New("custom rule-set redirect must stay on HTTPS without credentials")
	}
	if isUnsafeHostLiteral(request.URL.Hostname()) {
		return errors.New("custom rule-set redirect to non-public host is not allowed")
	}
	stripRedirectHeaders(request)
	return nil
}

func stripRedirectHeaders(request *http.Request) {
	for _, key := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Referer"} {
		request.Header.Del(key)
	}
}

func normalizeMirrorPrefix(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || len(trimmed) > 256 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("GitHub 镜像地址必须是有效的公网 HTTPS 前缀")
	}
	if isUnsafeHostLiteral(u.Hostname()) {
		return "", errors.New("GitHub 镜像地址不能指向本机或内网")
	}
	if !strings.HasSuffix(trimmed, "/") {
		trimmed += "/"
	}
	return trimmed, nil
}

func (m *Manager) mirrorForFetch() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.mirrorPrefix
}

func (m *Manager) fetch(ctx context.Context, address string, custom bool) ([]byte, error) {
	if dialer := m.proxyDialerForFetch(); dialer != nil {
		data, err, blocked := m.fetchViaProxyClient(ctx, address, custom, proxyDialerClient(dialer, custom))
		if blocked {
			return nil, err
		}
		if err == nil {
			return data, nil
		}
	} else if port := m.proxyPortForFetch(); port > 0 {
		data, err, blocked := m.fetchViaProxyClient(ctx, address, custom, proxyDownloadClient(port, custom))
		if blocked {
			return nil, err
		}
		if err == nil {
			return data, nil
		}
	}
	if mirror := m.mirrorForFetch(); mirror != "" && strings.HasPrefix(address, "https://raw.githubusercontent.com/") {
		mirrorCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		data, err := m.fetchViaClient(mirrorCtx, mirror+address, true, m.customClient)
		cancel()
		if err == nil {
			return data, nil
		}
	}
	client := m.client
	if custom {
		client = m.customClient
	}
	return m.fetchViaClient(ctx, address, custom, client)
}

func (m *Manager) fetchViaProxyClient(ctx context.Context, address string, custom bool, client *http.Client) ([]byte, error, bool) {
	if custom {
		u, err := url.Parse(address)
		if err != nil || u.Hostname() == "" {
			return nil, errors.New("cannot create rule-set download request"), true
		}
		if err := verifyPublicHostForProxy(ctx, u.Hostname()); err != nil {
			return nil, err, errors.Is(err, errSSRFBlocked)
		}
	}
	proxyCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	data, err := m.fetchViaClient(proxyCtx, address, custom, client)
	return data, err, errors.Is(err, errSSRFBlocked)
}

func (m *Manager) proxyDialerForFetch() func(ctx context.Context, network, addr string) (net.Conn, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.customSupplied {
		return nil
	}
	return m.proxyDialer
}

func (m *Manager) proxyPortForFetch() uint16 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.customSupplied {
		return 0
	}
	return m.localProxyPort
}

func proxyDialerClient(dialer func(ctx context.Context, network, addr string) (net.Conn, error), custom bool) *http.Client {
	redirect := checkRedirect
	if custom {
		redirect = checkProxyCustomRedirect
	}
	return &http.Client{
		Timeout: 12 * time.Second,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           dialer,
			TLSHandshakeTimeout:   8 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			DisableKeepAlives:     true,
		},
		CheckRedirect: redirect,
	}
}

func proxyDownloadClient(port uint16, custom bool) *http.Client {
	proxyURL, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(int(port)))
	redirect := checkRedirect
	if custom {
		redirect = checkProxyCustomRedirect
	}
	return &http.Client{
		Timeout:       12 * time.Second,
		Transport:     &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSHandshakeTimeout: 8 * time.Second, ResponseHeaderTimeout: 10 * time.Second},
		CheckRedirect: redirect,
	}
}

func checkProxyCustomRedirect(request *http.Request, via []*http.Request) error {
	if err := checkCustomRedirect(request, via); err != nil {
		return err
	}
	return verifyPublicHostForProxy(request.Context(), request.URL.Hostname())
}

func (m *Manager) fetchViaClient(ctx context.Context, address string, custom bool, client *http.Client) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errors.New("cannot create rule-set download request")
	}
	if custom && isUnsafeHostLiteral(request.URL.Hostname()) {
		return nil, errors.New("custom rule-set host must be a public address")
	}
	request.Header.Set("Accept-Encoding", "identity")
	response, err := client.Do(request)
	if err != nil {
		return nil, fetchError(ctx, err)
	}
	defer response.Body.Close()
	encoding := response.Header.Get("Content-Encoding")
	if response.StatusCode != http.StatusOK || response.ContentLength > maxCompressed || (encoding != "" && encoding != "identity") {
		return nil, errors.New("rule-set response status, encoding, or size is invalid")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxCompressed+1))
	if err != nil {
		return nil, fetchError(ctx, err)
	}
	if len(data) > maxCompressed {
		return nil, errors.New("rule-set download exceeds size limit")
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

func fetchError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errSSRFBlocked) {
		return errSSRFBlocked
	}
	for _, target := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, target) {
			return target
		}
	}
	return errors.New("rule-set download failed")
}
