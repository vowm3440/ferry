package ipc

import (
	"bytes"
	"context"
	"errors"
	"ferry/internal/safefetch"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type publicFeedFixture struct {
	testBackend
	body  []byte
	calls int
}

func (f *publicFeedFixture) FetchPublicSubscription(ctx context.Context, u, ua string) ([]byte, http.Header, error) {
	f.calls++
	if u != "https://feed.example/sub" || ua != "FerryTest" {
		return nil, nil, fmt.Errorf("bad request")
	}
	return f.body, http.Header{"Subscription-Userinfo": []string{"upload=1; download=2"}, "Set-Cookie": []string{"sensitive"}}, nil
}
func TestPublicSubscriptionRouteStreamsBoundedBody(t *testing.T) {
	token := strings.Repeat("f", 64)
	b := &publicFeedFixture{body: bytes.Repeat([]byte("a"), MaxBodySize+1)}
	h := NewHandler(token, b)
	payload := "{\"url\":\"https://feed.example/sub\",\"userAgent\":\"FerryTest\"}"
	w := request(h, "POST", "/v1/subscriptions/fetch", "bad", payload)
	if w.Code != 401 || b.calls != 0 {
		t.Fatal("unauthorized fetch")
	}
	w = request(h, "POST", "/v1/subscriptions/fetch", token, payload)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), b.body) || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Subscription-Userinfo") == "" {
		t.Fatalf("wire response status=%d bytes=%d", w.Code, w.Body.Len())
	}
}

func TestSubscriptionClientLimitAndErrorClassification(t *testing.T) {
	token := strings.Repeat("a", 64)
	headers := http.Header{"Profile-Title": []string{"example"}}
	large := bytes.Repeat([]byte("x"), safefetch.MaxSubscriptionBytes)
	cases := []struct {
		name            string
		code            int
		body            []byte
		contentType     string
		ok, unavailable bool
	}{
		{"bounded binary", 200, large, "application/octet-stream", true, false},
		{"oversize", 200, append(bytes.Clone(large), 'x'), "application/octet-stream", false, false},
		{"wrong format", 200, []byte("{}"), "application/json", false, false},
		{"old core", 404, nil, "", false, true}, {"offline", 503, nil, "", false, true}, {"rejected", 422, nil, "", false, false}, {"auth", 401, nil, "", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/v1/subscriptions/fetch" || r.Method != "POST" {
					t.Error("incorrect scope")
				}
				for k, v := range headers {
					w.Header()[k] = v
				}
				w.Header().Set("Set-Cookie", "private")
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(tc.code)
				_, _ = w.Write(tc.body)
			}))
			defer server.Close()
			client := NewClientWithDialer(token, func(ctx context.Context) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
			})
			defer client.Close()
			body, meta, err := client.FetchPublicSubscription(context.Background(), "https://feed.example/sub", "")
			if tc.ok {
				if err != nil || !bytes.Equal(body, tc.body) || meta.Get("Profile-Title") != "example" || meta.Get("Set-Cookie") != "" {
					t.Fatalf("invalid result: %v", err)
				}
			} else if err == nil || errors.Is(err, safefetch.ErrUnavailable) != tc.unavailable {
				t.Fatalf("wrong failure: %v", err)
			}
		})
	}
}
