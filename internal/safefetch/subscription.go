package safefetch

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

func Redirect(request *http.Request, via []*http.Request) error {
	if len(via) > 5 {
		return ErrPolicy
	}
	u, err := SubscriptionURL(request.URL.String())
	if err != nil {
		return err
	}
	for _, previous := range via {
		if (previous.URL.Scheme == "https" && u.Scheme != "https") ||
			(PublicHost(previous.URL.Hostname()) && !PublicHost(u.Hostname())) {
			return ErrPolicy
		}
	}
	ua := request.Header.Get("User-Agent")
	request.Header = make(http.Header)
	request.Header.Set("User-Agent", ua)
	return nil
}

func (e Endpoint) Fetch(ctx context.Context, raw, ua string, allowLocal bool) ([]byte, http.Header, error) {
	u, err := SubscriptionURL(raw)
	if err != nil || !ValidUserAgent(ua) || (!allowLocal && !PublicHost(u.Hostname())) {
		return nil, nil, ErrPolicy
	}
	dial := e.DialPublic
	if allowLocal && LocalHost(u.Hostname()) {
		dial = e.dialLocalOrigin
	}
	transport := pinnedTransport{dial: dial, maxHeaders: 64 << 10}
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: Redirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, ErrPolicy
	}
	req.Header.Set("User-Agent", ua)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, transportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, statusError(resp.StatusCode)
	}
	encoding := resp.Header.Get("Content-Encoding")
	if encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, nil, ErrPolicy
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxSubscriptionBytes+1))
	if err != nil {
		return nil, nil, transportError(err)
	}
	if len(body) > MaxSubscriptionBytes {
		return nil, nil, errors.New("订阅读取失败或解压后的内容超过 10 MiB")
	}
	return body, resp.Header, nil
}

func (e Endpoint) dialLocalOrigin(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil || e.Dial == nil {
		return nil, ErrPolicy
	}
	if LocalHost(host) {
		return e.Dial(ctx, network, addr)
	}
	return e.DialPublic(ctx, network, addr)
}

func statusError(code int) error {
	switch code {
	case 502, 503, 504:
		return ErrUnavailable
	default:
		return errors.New("远端服务器拒绝请求或响应无效")
	}
}
