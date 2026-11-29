package app

import (
	"net/http"
	"testing"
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
		if err := subscriptionRedirect(req, []*http.Request{origin}); err == nil {
			t.Fatalf("expected HTTPS public redirect to %s to be blocked", target)
		}
		httpTarget := "http://" + target[len("https://"):]
		reqHTTP, _ := http.NewRequest(http.MethodGet, httpTarget, nil)
		if err := subscriptionRedirect(reqHTTP, []*http.Request{httpOrigin}); err == nil {
			t.Fatalf("expected HTTP public redirect to %s to be blocked", httpTarget)
		}
	}

	// Redirecting from public host to another public host stays allowed.
	pubReq, _ := http.NewRequest(http.MethodGet, "https://cdn.example.net/sub", nil)
	if err := subscriptionRedirect(pubReq, []*http.Request{origin}); err != nil {
		t.Fatalf("expected public-to-public redirect to succeed, got: %v", err)
	}

	// Redirecting within an explicitly local subscription origin stays allowed.
	localOrigin, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3001/sub", nil)
	localTarget, _ := http.NewRequest(http.MethodGet, "http://127.0.0.1:3001/v2/sub", nil)
	if err := subscriptionRedirect(localTarget, []*http.Request{localOrigin}); err != nil {
		t.Fatalf("expected explicit local-to-local redirect to succeed, got: %v", err)
	}
}
