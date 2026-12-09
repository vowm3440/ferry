//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ferry/internal/app"
)

func TestLegacyProfileSelectionPreservesEveryOldFile(t *testing.T) {
	roaming, config := t.TempDir(), t.TempDir()
	legacy := filepath.Join(roaming, "Ferry.exe")
	file := filepath.Join(legacy, "EBWebView", "Default", "Preferences")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("old data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		override, done bool
		exe            string
		old            bool
	}{
		{false, false, "Ferry.exe", true}, {false, true, "Ferry.exe", false}, {true, false, "Ferry.exe", false}, {false, false, "Ferry-devtools.exe", false},
	} {
		p := selectWebViewProfile(config, roaming, tc.exe, tc.override, tc.done)
		want := filepath.Join(config, "webview2")
		if tc.old {
			want = legacy
		}
		if p.path != want || p.legacy != tc.old {
			t.Fatal(tc, p)
		}
		if data, err := os.ReadFile(file); err != nil || string(data) != "old data" {
			t.Fatal("legacy contents changed", err)
		}
	}
}

type legacyPrefsStore struct {
	bytes []byte
	fail  bool
}

func (s *legacyPrefsStore) Load() ([]byte, error) { return s.bytes, nil }
func (s *legacyPrefsStore) Save(b []byte) error {
	if s.fail {
		return errors.New("write failure")
	}
	s.bytes = bytes.Clone(b)
	return nil
}

func bootRequest(h http.Handler, method, path, gen, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://wails.localhost"+path, strings.NewReader(body))
	r.Header.Set("x-wails-window-name", "ferry-"+gen)
	if method == "GET" {
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
	}
	if method == "POST" {
		r.Header.Set("Origin", "http://wails.localhost")
		r.Header.Set("X-Ferry-Migration", token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestMainNavigationOwnsLeaseAndLegacyReadReceipt(t *testing.T) {
	db := &legacyPrefsStore{fail: true}
	s, err := app.NewPersistentSession(nil, db)
	if err != nil {
		t.Fatal(err)
	}
	s.SetTelemetryWindow(1, true)
	static := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `<script src="/theme-init.js"></script>`) })
	h := wrapBootAssets(static, s, true)
	first := bootRequest(h, "GET", "/", "1", "", "").Body.String()
	token := regexp.MustCompile(`data-legacy-read="([^"]+)"`).FindStringSubmatch(first)
	if len(token) != 2 {
		t.Fatalf("missing migration document %s", first)
	}
	if s.LegacyBootPrefsRead() {
		t.Fatal("shell delivery is not a completed read")
	}
	receipt := func(gen, body, key string) int { return bootRequest(h, "POST", "/legacy-boot", gen, body, key).Code }
	body := `{"theme":"dark","language":null}`
	if receipt("2", body, token[1]) < 400 || receipt("1", body, "wrong") < 400 || receipt("1", "{}", token[1]) < 400 {
		t.Fatal("accepted an unconfirmed or foreign read")
	}
	if receipt("1", body, token[1]) < 400 || s.LegacyBootPrefsRead() {
		t.Fatal("storage error acknowledged")
	}
	if got := receipt("1", body+" trailing", token[1]); got != http.StatusBadRequest {
		t.Fatalf("malformed receipt returned %d", got)
	}
	normal := bootRequest(h, "GET", "/", "1", "", "").Body.String()
	if strings.Contains(normal, "data-legacy-read") || !strings.Contains(normal, "data-telemetry-lease") {
		t.Fatal("normal home after failed migration", normal)
	}
	db.fail = false
	h = wrapBootAssets(static, s, true) // next eligible launch retries.
	second := bootRequest(h, "GET", "/", "1", "", "").Body.String()
	token = regexp.MustCompile(`data-legacy-read="([^"]+)"`).FindStringSubmatch(second)
	if len(token) != 2 || receipt("1", body, token[1]) != http.StatusNoContent || !s.LegacyBootPrefsRead() {
		t.Fatal("retry did not commit")
	}
	normal = bootRequest(h, "GET", "/", "1", "", "").Body.String()
	reload := bootRequest(h, "GET", "/", "1", "", "").Body.String()
	if normal == reload || !strings.Contains(reload, "data-telemetry-lease") {
		t.Fatal("reload reused a document lease")
	}
	s.SetTelemetryWindow(2, true)
	if bootRequest(h, "GET", "/", "1", "", "").Code != http.StatusConflict {
		t.Fatal("retired window renewed a lease")
	}
	js := bootRequest(h, "GET", "/theme-init.js", "2", "", "").Body.String()
	if strings.Contains(js, "localStorage") || !strings.Contains(js, "dark") {
		t.Fatal("wrong normal desktop script", js)
	}
}
