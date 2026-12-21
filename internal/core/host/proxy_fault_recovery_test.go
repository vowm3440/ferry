//go:build with_clash_api

package host

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"ferry/internal/spec"
)

func TestReleaseGateProxyFaultRecovery(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "release-gate-http-ok")
	}))
	defer origin.Close()
	proxyA, proxyB := newSOCKS(t), newSOCKS(t)
	config := hostFixture(t, proxyA.Addr().(*net.TCPAddr).Port)
	second := hostFixture(t, proxyB.Addr().(*net.TCPAddr).Port).Nodes[0]
	second.ID, second.Tag = "n2", "proxy-b"
	config.Nodes[0].ID, config.Nodes[0].Tag = "n1", "proxy-a"
	config.Nodes = append(config.Nodes, second)
	config.Groups = []spec.Group{{ID: "proxy-select", Name: "Release gate", Type: "select", Members: []string{"n1", "n2"}}}
	config.Mode = "global"

	h := New()
	if err := h.Start(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	port := config.Inbound.MixedPort
	defer func() { _ = h.Stop(context.Background()) }()
	if err := h.SelectNode(context.Background(), "proxy-select", "n1"); err != nil {
		t.Fatal(err)
	}
	if status, body, err := releaseGateProxyGet(port, origin.URL); err != nil || status != http.StatusOK || body != "release-gate-http-ok" {
		t.Fatalf("proxy-a initial request: status=%d body=%q err=%v", status, body, err)
	}
	if proxyA.requests.Load() != 1 {
		t.Fatalf("initial request did not traverse proxy-a: %d", proxyA.requests.Load())
	}
	if err := proxyA.Listener.Close(); err != nil {
		t.Fatal(err)
	}
	if status, body, err := releaseGateProxyGet(port, origin.URL); err == nil && status == http.StatusOK && body == "release-gate-http-ok" {
		t.Fatal("request unexpectedly succeeded through the failed proxy-a")
	}
	if err := h.SelectNode(context.Background(), "proxy-select", "n2"); err != nil {
		t.Fatal(err)
	}
	if status, body, err := releaseGateProxyGet(port, origin.URL); err != nil || status != http.StatusOK || body != "release-gate-http-ok" {
		t.Fatalf("proxy-b recovery request: status=%d body=%q err=%v", status, body, err)
	}
	if proxyB.requests.Load() != 1 {
		t.Fatalf("recovered request did not traverse proxy-b: %d", proxyB.requests.Load())
	}
	if err := h.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertReleaseGateHostStopped(t, h, port)
}

func TestReleaseGateTunExitClean(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "core-stopped")
	}))
	defer origin.Close()
	proxy := newSOCKS(t)
	config := hostFixture(t, proxy.Addr().(*net.TCPAddr).Port)
	config.Mode = "global"
	h := New()
	if err := h.Start(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	port := config.Inbound.MixedPort
	if status, body, err := releaseGateProxyGet(port, origin.URL); err != nil || status != http.StatusOK || body != "core-stopped" {
		t.Fatalf("pre-stop core traffic failed: status=%d body=%q err=%v", status, body, err)
	}
	if err := h.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertReleaseGateHostStopped(t, h, port)
}

func releaseGateProxyGet(port uint16, target string) (int, string, error) {
	proxyURL, err := url.Parse("http://127.0.0.1:" + strconv.Itoa(int(port)))
	if err != nil {
		return 0, "", err
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
	response, err := client.Get(target)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	return response.StatusCode, string(body), err
}

func assertReleaseGateHostStopped(t *testing.T, h *Host, port uint16) {
	t.Helper()
	state := h.Status()
	if state.Status != "stopped" || state.TunEnabled || state.MixedPort != 0 {
		t.Fatalf("core state retained runtime values after stop: %+v", state)
	}
	h.mu.RLock()
	current, subscriptions, active := h.current, h.subscriptions, h.traffic.ActiveConns
	h.mu.RUnlock()
	if current != nil || subscriptions != nil || active != 0 {
		t.Fatalf("runtime resources remain after stop: instance=%v subscriptions=%v active=%d", current != nil, subscriptions != nil, active)
	}
	connection, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(int(port)), 150*time.Millisecond)
	if err == nil {
		_ = connection.Close()
		t.Fatal("mixed inbound port remains open after stop")
	}
}
