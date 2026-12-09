package app

import (
	"ferry/internal/safefetch"
	"net/http"
	"testing"
)

func TestSubscriptionRedirectRetainsOnlyUserAgent(t *testing.T) {
	origin, _ := http.NewRequest("GET", "https://source.example/sub", nil)
	next, _ := http.NewRequest("GET", "https://cdn.example/sub", nil)
	for _, h := range []string{"Referer", "Authorization", "Cookie", "Proxy-Authorization", "X-Api-Key"} {
		next.Header.Set(h, "secret")
	}
	next.Header.Set("User-Agent", "fixture")
	if err := safefetch.Redirect(next, []*http.Request{origin}); err != nil {
		t.Fatal(err)
	}
	if len(next.Header) != 1 || next.Header.Get("User-Agent") != "fixture" {
		t.Fatal("redirect retained sensitive headers")
	}
}
