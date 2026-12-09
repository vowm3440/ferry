package app

import (
	"context"
	"encoding/base64"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ferry/internal/ipc"
	"ferry/internal/safefetch"
)

func isPublicSubscriptionHost(host string) bool { return safefetch.PublicHost(host) }

func subscriptionURL(raw string) (*url.URL, error) { return safefetch.SubscriptionURL(raw) }

func subscriptionURLFragment(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Fragment == "" {
		return ""
	}
	decoded, err := url.PathUnescape(u.Fragment)
	if err != nil {
		decoded = u.Fragment
	}
	name, err := subName(decoded)
	if err != nil || name == defaultSubName {
		return ""
	}
	return name
}

type subscriptionGet func(context.Context, string, string) ([]byte, http.Header, error)

func fetchSubscription(ctx context.Context, raw, ua string) ([]byte, http.Header, error) {
	return safefetch.DirectEndpoint().Fetch(ctx, raw, ua, true)
}

func (s *Session) downloadSubscription(ctx context.Context, raw, ua, mirror string) ([]byte, http.Header, error) {
	return s.fetchSubscriptionWith(ctx, raw, ua, mirror, fetchSubscription)
}

func (s *Session) fetchSubscriptionWith(ctx context.Context, raw, ua, mirror string, direct subscriptionGet) ([]byte, http.Header, error) {
	u, err := subscriptionURL(raw)
	if err != nil || !safefetch.ValidUserAgent(ua) {
		return nil, nil, safefetch.ErrPolicy
	}
	if safefetch.LocalHost(u.Hostname()) {
		return direct(ctx, u.String(), ua)
	}
	s.mu.Lock()
	remote, mode := s.remote, s.config.Mode
	s.mu.Unlock()
	var proxy subscriptionGet
	if remote != nil && mode != "direct" {
		probeCtx, cancel := context.WithTimeout(ctx, time.Second)
		state, err := remote.Status(probeCtx)
		cancel()
		if err != nil {
			return nil, nil, errors.New("无法确认内核状态，请稍后重试")
		}
		if state.Status != "running" && state.Status != "stopped" && state.Status != "error" {
			return nil, nil, errors.New("内核状态正在变更，请稍后重试")
		}
		if state.Status == "running" && state.Mode != "direct" {
			fetcher, ok := remote.(ipc.PublicSubscriptionFetcher)
			if !ok {
				return nil, nil, errors.New("当前内核不支持安全订阅下载")
			}
			proxy = fetcher.FetchPublicSubscription
		}
	}
	return publicSubFallbacks(ctx, u.String(), ua, mirror, proxy, direct)
}

func publicSubFallbacks(ctx context.Context, raw, ua, mirror string, proxy, direct subscriptionGet) ([]byte, http.Header, error) {
	u, err := safefetch.PublicSubscriptionURL(raw, ua)
	if err != nil {
		return nil, nil, err
	}
	if proxy != nil {
		proxyCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		body, h, err := proxy(proxyCtx, u.String(), ua)
		cancel()
		if err == nil || !errors.Is(err, safefetch.ErrUnavailable) || ctx.Err() != nil {
			return body, h, err
		}
	}
	mirror = normalizeGitHubMirror(mirror)
	if mirror != "" && strings.HasPrefix(u.String(), "https://raw.githubusercontent.com/") {
		if validateGitHubMirror(mirror) != nil {
			return nil, nil, safefetch.ErrPolicy
		}
		target, err := safefetch.PublicSubscriptionURL(mirror+u.String(), ua)
		if err != nil {
			return nil, nil, err
		}
		mirrorCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		body, h, err := direct(mirrorCtx, target.String(), ua)
		cancel()
		if err == nil || !errors.Is(err, safefetch.ErrUnavailable) || ctx.Err() != nil {
			return body, h, err
		}
	}
	return direct(ctx, u.String(), ua)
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
	view.WebPageURL = safeExternalSubURL(headers.Get("profile-web-page-url"))
	view.SupportURL = safeExternalSubURL(headers.Get("support-url"))
	view.Announce = decodeSubAnnounce(headers.Get("announce"))
	return view
}

func safeExternalSubURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 512 || strings.ContainsFunc(trimmed, unicode.IsControl) {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	if !isPublicSubscriptionHost(u.Hostname()) {
		return ""
	}
	return u.String()
}

func decodeSubAnnounce(raw string) string {
	val := strings.TrimSpace(raw)
	if val == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(val), "base64:") {
		encoded := strings.TrimSpace(val[len("base64:"):])
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(encoded)
		}
		if err != nil {
			return ""
		}
		val = string(decoded)
	}
	if !utf8.ValidString(val) {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(val) {
		if count >= 300 {
			b.WriteString("…")
			break
		}
		if unicode.IsControl(r) {
			if r == '\n' || r == '\r' || r == '\t' {
				b.WriteByte(' ')
				count++
			}
			continue
		}
		b.WriteRune(r)
		count++
	}
	return strings.TrimSpace(b.String())
}

func contentDispositionTitle(headers http.Header) string {
	raw := strings.TrimSpace(headers.Get("Content-Disposition"))
	if raw == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(raw)
	if err != nil {
		return ""
	}
	file := strings.TrimSpace(params["filename"])
	if file == "" {
		return ""
	}
	base := path.Base(strings.ReplaceAll(file, `\`, "/"))
	for _, ext := range []string{".yaml", ".yml", ".json", ".txt", ".conf"} {
		if strings.HasSuffix(strings.ToLower(base), ext) {
			base = base[:len(base)-len(ext)]
			break
		}
	}
	name, err := subName(base)
	if err != nil || name == defaultSubName {
		return ""
	}
	return name
}

func profileTitle(headers http.Header) string {
	value := strings.TrimSpace(headers.Get("profile-title"))
	if value == "" {
		return ""
	}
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
