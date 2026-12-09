package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"ferry/internal/safefetch"
)

// PublicSubscriptionFetcher is deliberately narrower than a proxy or a generic HTTP request.
type PublicSubscriptionFetcher interface {
	FetchPublicSubscription(context.Context, string, string) ([]byte, http.Header, error)
}

const subscriptionPath = "/v1/subscriptions/fetch"

type subscriptionRequest struct {
	URL       string `json:"url"`
	UserAgent string `json:"userAgent"`
}

// Only subscription metadata crosses this boundary, never cookies, redirects or proxy headers.
func subscriptionMetadata(h http.Header) http.Header {
	out := make(http.Header)
	for _, name := range []string{"Profile-Title", "Content-Disposition", "Profile-Update-Interval", "Subscription-Userinfo", "Profile-Web-Page-Url", "Support-Url", "Announce"} {
		v := h.Get(name)
		if v != "" && len(v) <= 4096 && !strings.ContainsAny(v, "\r\n\x00") {
			out.Set(name, v)
		}
	}
	return out
}

func registerSubscription(mux *http.ServeMux, b Backend) {
	fetcher, ok := b.(PublicSubscriptionFetcher)
	if !ok {
		return
	}
	mux.HandleFunc("POST "+subscriptionPath, func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		var input subscriptionRequest
		if !readJSON(w, r, &input) {
			return
		}
		if _, err := safefetch.PublicSubscriptionURL(input.URL, input.UserAgent); err != nil {
			writeError(w, http.StatusBadRequest, "公网订阅请求无效")
			return
		}
		body, headers, err := fetcher.FetchPublicSubscription(r.Context(), input.URL, input.UserAgent)
		if errors.Is(err, safefetch.ErrResolver) {
			writeError(w, http.StatusConflict, safefetch.ErrResolver.Error())
			return
		}
		if errors.Is(err, safefetch.ErrUnavailable) {
			writeError(w, http.StatusServiceUnavailable, "代理订阅通道暂不可用")
			return
		}
		if err != nil || len(body) > safefetch.MaxSubscriptionBytes {
			writeError(w, http.StatusUnprocessableEntity, "公网订阅下载未通过校验")
			return
		}
		for name, values := range subscriptionMetadata(headers) {
			w.Header()[name] = values
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	})
}

func (c *Client) FetchPublicSubscription(ctx context.Context, rawURL, userAgent string) ([]byte, http.Header, error) {
	if _, err := safefetch.PublicSubscriptionURL(rawURL, userAgent); err != nil {
		return nil, nil, err
	}
	payload, err := json.Marshal(subscriptionRequest{URL: rawURL, UserAgent: userAgent})
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://ferry"+subscriptionPath, bytes.NewReader(payload))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, errors.New("无法连接已验证的内核订阅通道")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusServiceUnavailable:
		return nil, nil, safefetch.ErrUnavailable
	case http.StatusConflict:
		return nil, nil, safefetch.ErrResolver
	case http.StatusOK:
	default:
		return nil, nil, errors.New("内核拒绝了公网订阅请求")
	}
	if resp.Header.Get("Content-Type") != "application/octet-stream" || resp.ContentLength > safefetch.MaxSubscriptionBytes {
		return nil, nil, errors.New("内核订阅响应格式或长度无效")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, safefetch.MaxSubscriptionBytes+1))
	if err != nil || len(body) > safefetch.MaxSubscriptionBytes {
		return nil, nil, errors.New("内核订阅响应不完整或超过上限")
	}
	return body, subscriptionMetadata(resp.Header), nil
}
