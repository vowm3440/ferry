package app

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"ferry/internal/convert"
)

var subCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")

func isNonPublicSubIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return true
	}
	u := addr.Unmap()
	return u.IsLoopback() || u.IsPrivate() || u.IsLinkLocalUnicast() ||
		u.IsLinkLocalMulticast() || u.IsMulticast() || u.IsUnspecified() ||
		subCGNATPrefix.Contains(u)
}

func isPublicSubscriptionHost(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return false
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return !isNonPublicSubIP(ip)
	}
	return true
}

func (s *Session) runningProxyURL(ctx context.Context) string {
	s.mu.Lock()
	port := s.config.Inbound.MixedPort
	remote := s.remote
	s.mu.Unlock()
	if port == 0 || remote == nil {
		return ""
	}
	probeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	st, err := remote.Status(probeCtx)
	if err != nil || st.Status != "running" {
		return ""
	}
	return "http://127.0.0.1:" + strconv.Itoa(int(port))
}

func subscriptionTransport(publicOrigin bool, redirected *atomic.Bool, proxyURL *url.URL) *http.Transport {
	var usedProxy atomic.Bool
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			if !publicOrigin || !redirected.Load() || usedProxy.Load() {
				return nil
			}
			ap, err := netip.ParseAddrPort(address)
			if err != nil || isNonPublicSubIP(ap.Addr()) {
				return errors.New("拒绝将公网订阅重定向至本机或内网地址")
			}
			return nil
		},
	}
	return &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if proxyURL != nil {
				usedProxy.Store(true)
				return proxyURL, nil
			}
			p, err := http.ProxyFromEnvironment(req)
			usedProxy.Store(p != nil)
			return p, err
		},
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	}
}

func subscriptionURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || len(raw) > 4096 || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("订阅地址须为有效的 HTTP 或 HTTPS 地址，且不能包含用户信息或片段")
	}
	return u, nil
}

func fetchSubscription(ctx context.Context, raw, ua string) ([]byte, http.Header, error) {
	return fetchSubscriptionWithProxy(ctx, raw, ua, "")
}

func fetchSubscriptionWithProxy(ctx context.Context, raw, ua, proxyAddr string) ([]byte, http.Header, error) {
	return fetchSubscriptionWithOptions(ctx, raw, ua, proxyAddr, "")
}

func fetchSubscriptionWithOptions(ctx context.Context, raw, ua, proxyAddr, githubMirror string) ([]byte, http.Header, error) {
	u, err := subscriptionURL(raw)
	if err != nil {
		return nil, nil, err
	}
	if len(ua) > 256 || strings.ContainsAny(ua, "\r\n\x00") {
		return nil, nil, errors.New("订阅 User-Agent 无效")
	}
	publicOrigin := isPublicSubscriptionHost(u.Hostname())
	if proxyAddr != "" && publicOrigin {
		if parsedProxy, pErr := url.Parse(proxyAddr); pErr == nil {
			proxyCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			body, hdrs, pFetchErr := doFetchSubscription(proxyCtx, u, ua, publicOrigin, parsedProxy)
			cancel()
			if pFetchErr == nil {
				return body, hdrs, nil
			}
		}
	}
	if mirror := normalizeGitHubMirror(githubMirror); mirror != "" && strings.HasPrefix(u.String(), "https://raw.githubusercontent.com/") {
		if mu, mErr := subscriptionURL(mirror + u.String()); mErr == nil {
			mirrorCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
			body, hdrs, mFetchErr := doFetchSubscription(mirrorCtx, mu, ua, true, nil)
			cancel()
			if mFetchErr == nil {
				return body, hdrs, nil
			}
		}
	}
	return doFetchSubscription(ctx, u, ua, publicOrigin, nil)
}

func doFetchSubscription(ctx context.Context, u *url.URL, ua string, publicOrigin bool, proxyURL *url.URL) ([]byte, http.Header, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, errors.New("无法创建订阅请求")
	}
	request.Header.Set("User-Agent", ua)
	var redirected atomic.Bool
	transport := subscriptionTransport(publicOrigin, &redirected, proxyURL)
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if err := subscriptionRedirect(req, via); err != nil {
				return err
			}
			redirected.Store(true)
			return nil
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, nil, errors.New("订阅下载失败，请检查网络或地址")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, nil, errors.New("订阅服务器返回失败状态（" + strconv.Itoa(response.StatusCode) + "）")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, convert.MaxBytes+1))
	if err != nil || len(body) > convert.MaxBytes {
		return nil, nil, errors.New("订阅读取失败或解压后的内容超过 10 MiB")
	}
	return body, response.Header.Clone(), nil
}

func subscriptionRedirect(request *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("订阅重定向次数过多")
	}
	if _, err := subscriptionURL(request.URL.String()); err != nil {
		return err
	}
	if len(via) > 0 && via[len(via)-1].URL.Scheme == "https" && request.URL.Scheme != "https" {
		return errors.New("拒绝将 HTTPS 订阅重定向到明文 HTTP")
	}
	if len(via) > 0 && isPublicSubscriptionHost(via[0].URL.Hostname()) && !isPublicSubscriptionHost(request.URL.Hostname()) {
		return errors.New("拒绝将公网订阅重定向至本机或内网地址")
	}
	request.Header.Del("Referer") // A subscription path/query often contains a token.
	return nil
}

func subscriptionMetadata(headers http.Header, raw, ua string, auto bool, interval int) Subscription {
	u, _ := subscriptionURL(raw) // checked before the request
	view := Subscription{URLMasked: u.Scheme + "://" + u.Host + "/****", UserAgent: ua, AutoUpdate: auto, IntervalHours: interval}
	if u.Scheme == "http" {
		view.Warnings = []string{"此订阅使用未加密的 HTTP，地址与节点内容可能被网络中的第三方读取"}
	}
	if hours, err := strconv.Atoi(headers.Get("profile-update-interval")); err == nil && hours >= 1 && hours <= 720 {
		view.IntervalHours = hours
	}
	var parsed detectedUsage
	parseUserInfoString(&parsed, headers.Get("subscription-userinfo"))
	finalizeDetectedUsage(&parsed)
	view.UsedBytes = parsed.usedBytes
	view.TotalBytes = parsed.totalBytes
	view.RemainingBytes = parsed.remainingBytes
	view.ExpiresAt = parsed.expiresAt
	return view
}

func profileTitle(headers http.Header) string {
	value := headers.Get("profile-title")
	if strings.HasPrefix(value, "base64:") {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, "base64:"))
		if err != nil {
			return ""
		}
		value = string(decoded)
	}
	name, err := subName(value)
	if err != nil {
		return ""
	}
	return name
}
