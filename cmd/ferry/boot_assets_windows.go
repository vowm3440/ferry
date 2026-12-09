//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"ferry/internal/app"
)

const desktopOrigin = "http://wails.localhost"

type bootAssets struct {
	next              http.Handler
	session           *app.Session
	mu                sync.Mutex
	legacy, attempted bool
	window, token     string
}

func wrapBootAssets(next http.Handler, session *app.Session, legacy bool) http.Handler {
	return &bootAssets{next: next, session: session, legacy: legacy}
}

func (a *bootAssets) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/theme-init.js":
		theme, lang := a.session.BootPrefs()
		serveBoot(w, "application/javascript", buildThemeInitScript(theme, lang))
	case "/legacy-boot.js":
		if !a.legacy {
			http.NotFound(w, r)
			return
		}
		serveBoot(w, "application/javascript", legacyReadScript)
	case "/legacy-boot":
		a.receipt(w, r)
	case "/", "/index.html":
		if mainNavigation(r) {
			a.document(w, r)
			return
		}
		a.next.ServeHTTP(w, r)
	default:
		a.next.ServeHTTP(w, r)
	}
}

func mainNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet || !strings.HasPrefix(r.Header.Get("x-wails-window-name"), "ferry-") {
		return false
	}
	dest := r.Header.Get("Sec-Fetch-Dest")
	if dest != "" {
		return dest == "document" && r.Header.Get("Sec-Fetch-Mode") == "navigate"
	}
	// Some WebView2 versions withhold Fetch Metadata from WebResourceRequested. Their main
	// navigation still carries the browser's explicit HTML Accept header.
	return strings.Contains(r.Header.Get("Accept"), "text/html") && r.Header.Get("Sec-Fetch-Mode") == ""
}

func serveBoot(w http.ResponseWriter, kind, body string) {
	w.Header().Set("Content-Type", kind+"; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Del("Content-Length")
	_, _ = io.WriteString(w, body)
}

func (a *bootAssets) document(w http.ResponseWriter, r *http.Request) {
	window := r.Header.Get("x-wails-window-name")
	gen, _ := strconv.ParseUint(strings.TrimPrefix(window, "ferry-"), 10, 64)
	a.mu.Lock()
	lease := a.session.BeginTelemetryDocument(gen)
	if lease == "" {
		a.mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		return
	}
	a.window, a.token = "", ""
	migrate := a.legacy && !a.attempted && !a.session.LegacyBootPrefsRead()
	if migrate {
		a.attempted = true
		a.window, a.token = window, lease
	}
	a.mu.Unlock()
	if migrate {
		body := `<!doctype html><meta charset="utf-8"><title>Ferry</title><script defer src="/legacy-boot.js" data-legacy-read="` + html.EscapeString(lease) + `"></script>`
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'; base-uri 'none'")
		serveBoot(w, "text/html", body)
		return
	}
	a.applicationDocument(w, r, lease)
}

// Buffer just the index document so the per-navigation lease is embedded in that response.
// The Wails handler still owns bundled files and dev-server routing.
type indexResponse struct {
	http.ResponseWriter
	body   bytes.Buffer
	status int
}

func (r *indexResponse) WriteHeader(s int)           { r.status = s }
func (r *indexResponse) Write(p []byte) (int, error) { return r.body.Write(p) }

func (a *bootAssets) applicationDocument(w http.ResponseWriter, r *http.Request, lease string) {
	req := r.Clone(r.Context())
	for _, key := range []string{"Accept-Encoding", "If-Modified-Since", "If-None-Match", "Range"} {
		req.Header.Del(key)
	}
	rec := &indexResponse{ResponseWriter: w, status: http.StatusOK}
	a.next.ServeHTTP(rec, req)
	if rec.status != http.StatusOK {
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
		return
	}
	const script = `src="/theme-init.js"`
	body := strings.Replace(rec.body.String(), script, `data-telemetry-lease="`+html.EscapeString(lease)+`" `+script, 1)
	w.Header().Del("ETag")
	serveBoot(w, "text/html", body)
}

func buildThemeInitScript(theme, lang string) string {
	return fmt.Sprintf(`(function(){var t=%q,l=%q;window.__FERRY_BOOT__={theme:t,language:l};var d=window.matchMedia&&window.matchMedia('(prefers-color-scheme: dark)').matches;document.documentElement.dataset.theme=(t==='dark'||t==='light')?t:(d?'dark':'light');document.documentElement.lang=l;})();`, theme, lang)
}

// A receipt is minted only for the migration document on the actual legacy origin. A failed or
// blocked read sends nothing. Let the ordinary UI start in all cases and retry on a later launch.
//
//go:embed legacy-boot.js
var legacyReadScript string

func (a *bootAssets) receipt(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r.Method != http.MethodPost || !a.legacy || a.token == "" || r.Header.Get("Origin") != desktopOrigin ||
		r.Header.Get("x-wails-window-name") != a.window || r.Header.Get("X-Ferry-Migration") != a.token {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var fields struct{ Theme, Language json.RawMessage }
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512))
	theme, language := "", ""
	if err != nil || json.Unmarshal(data, &fields) != nil || json.Unmarshal(fields.Theme, &theme) != nil || json.Unmarshal(fields.Language, &language) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if err = a.session.ImportLegacyBootPrefs(theme, language); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	a.token = ""
	w.WriteHeader(http.StatusNoContent)
}
