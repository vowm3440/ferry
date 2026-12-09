package app

import (
	"context"
	"net/http"
	"testing"

	"errors"
	"ferry/internal/ipc"
	"ferry/internal/safefetch"
	"slices"
)

func TestSEC2SubscriptionRedirectBlocksPublicToPrivateOrLoopback(t *testing.T) {
	origin, _ := http.NewRequest(http.MethodGet, "https://airport.example.com/sub", nil)
	httpOrigin, _ := http.NewRequest(http.MethodGet, "http://airport.example.com/sub", nil)
	blockedTargets := []string{
		"https://127.0.0.1:8080/secret",
		"https://localhost/secret",
		"https://api.localhost/secret",
		"https://169.254.169.254/latest/meta-data",
		"https://10.0.0.5/internal",
		"https://172.16.0.1/internal",
		"https://192.168.1.1/admin",
		"https://100.64.0.1/cgnat",
		"https://[::1]/secret",
	}
	for _, target := range blockedTargets {
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		if err := safefetch.Redirect(req, []*http.Request{origin}); err == nil {
			t.Fatalf("expected HTTPS public redirect to %s to be blocked", target)
		}
		httpTarget := "http://" + target[len("https://"):]
		reqHTTP, _ := http.NewRequest(http.MethodGet, httpTarget, nil)
		if err := safefetch.Redirect(reqHTTP, []*http.Request{httpOrigin}); err == nil {
			t.Fatalf("expected HTTP public redirect to %s to be blocked", httpTarget)
		}
	}

	// Redirecting from public host to another public host stays allowed.
	pubReq, _ := http.NewRequest(http.MethodGet, "https://cdn.example.net/sub", nil)
	if err := safefetch.Redirect(pubReq, []*http.Request{origin}); err != nil {
		t.Fatalf("expected public-to-public redirect to succeed, got: %v", err)
	}

	// Redirecting within an explicitly local subscription origin stays allowed.
	localOrigin, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3001/sub", nil)
	localTarget, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3001/v2/sub", nil)
	if err := safefetch.Redirect(localTarget, []*http.Request{localOrigin}); err != nil {
		t.Fatalf("expected explicit local-to-local redirect to succeed, got: %v", err)
	}
}

type subscriptionRemote struct {
	*remoteFixture
	fetch subscriptionGet
}

func (r *subscriptionRemote) FetchPublicSubscription(ctx context.Context, raw, ua string) ([]byte, http.Header, error) {
	return r.fetch(ctx, raw, ua)
}

func TestSubscriptionChoosesUserOrAuthenticatedCore(t *testing.T) {
	remote := &subscriptionRemote{remoteFixture: &remoteFixture{state: ipc.State{Status: "running", Mode: "rule"}}}
	session := NewSession(remote)
	var path string
	route := func(name string) subscriptionGet {
		return func(_ context.Context, _ string, ua string) ([]byte, http.Header, error) {
			if ua != "test-agent" {
				t.Fatal("lost user agent")
			}
			path = name
			return []byte("feed"), http.Header{"Subscription-Userinfo": []string{"total=8"}}, nil
		}
	}
	remote.fetch = route("core")
	for _, tc := range []struct{ mode, state, target, want string }{
		{"rule", "running", "https://fixture.invalid/feed", "core"},
		{"direct", "running", "https://fixture.invalid/feed", "gui"},
		{"rule", "stopped", "https://fixture.invalid/feed", "gui"},
		{"rule", "running", "http://127.0.0.1/feed", "gui"},
	} {
		session.config.Mode, remote.state.Status = tc.mode, tc.state
		path = ""
		body, h, err := session.fetchSubscriptionWith(context.Background(), tc.target, "test-agent", "", route("gui"))
		if err != nil || path != tc.want || string(body) != "feed" || h.Get("Subscription-Userinfo") != "total=8" {
			t.Fatalf("wrong download path for %s %s: %s %v", tc.mode, tc.state, path, err)
		}
	}
}

func TestSubscriptionFallbackOnlyOnAvailability(t *testing.T) {
	const source = "https://raw.githubusercontent.com/fixture/never-fetched"
	const mirror = "https://mirror.invalid/"
	for _, tc := range []struct {
		proxy, mirror error
		want          []string
	}{
		{safefetch.ErrPolicy, nil, []string{"proxy"}},
		{safefetch.ErrUnavailable, safefetch.ErrPolicy, []string{"proxy", mirror + source}},
		{safefetch.ErrUnavailable, safefetch.ErrUnavailable, []string{"proxy", mirror + source, source}},
		{safefetch.ErrUnavailable, nil, []string{"proxy", mirror + source}},
	} {
		var paths []string
		proxy := func(context.Context, string, string) ([]byte, http.Header, error) {
			paths = append(paths, "proxy")
			return nil, nil, tc.proxy
		}
		direct := func(_ context.Context, raw, _ string) ([]byte, http.Header, error) {
			paths = append(paths, raw)
			if raw == mirror+source {
				return nil, nil, tc.mirror
			}
			return nil, nil, nil
		}
		_, _, err := publicSubFallbacks(context.Background(), source, "", mirror, proxy, direct)
		if !slices.Equal(paths, tc.want) || (errors.Is(err, safefetch.ErrPolicy) != (tc.proxy == safefetch.ErrPolicy || tc.mirror == safefetch.ErrPolicy)) {
			t.Fatalf("unexpected fallback sequence: %v error=%v", paths, err)
		}
	}
}
