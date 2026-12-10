package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"ferry/internal/release"
)

func TestAlphaChannelSettingsAndURLResolution(t *testing.T) {
	feed, err := release.RequireUpdateFeed()
	if err != nil {
		t.Fatal(err)
	}
	src := UpdateSource{
		ManifestURL:      feed.ManifestURL,
		BetaManifestURL:  feed.BetaManifestURL,
		AlphaManifestURL: feed.AlphaManifestURL,
	}
	if got := resolveManifestURL(src, "alpha"); !strings.Contains(got, "/releases/download/manifest-alpha/manifest-alpha.json") {
		t.Fatalf("unexpected alpha manifest URL: %s", got)
	}

	prev := release.Version
	t.Cleanup(func() { release.Version = prev })
	release.Version = "1.1.0-alpha.1"
	if got := defaultSettings().UpdateChannel; got != "alpha" {
		t.Fatalf("expected alpha default update channel for %s, got %q", release.Version, got)
	}
	release.Version = "1.1.0"
	if got := defaultSettings().UpdateChannel; got != "stable" {
		t.Fatalf("expected stable default update channel for %s, got %q", release.Version, got)
	}

	s, _ := emptySession()
	settingsSvc := &Settings{s}
	cfg, err := settingsSvc.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg.UpdateChannel = "alpha"
	if err := settingsSvc.Set(context.Background(), cfg); err != nil {
		t.Fatalf("expected Settings.Set to accept alpha channel, got: %v", err)
	}
	cfg.UpdateChannel = "nightly"
	if err := settingsSvc.Set(context.Background(), cfg); err == nil {
		t.Fatal("expected Settings.Set to reject unknown channel")
	}
}

func TestAlphaChannelCandidateSelectionAndFailClosedGuards(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("alpha setup fixture")
	sum := sha256.Sum256(payload)
	makeSigned := func(ver, ch, base string) ([]byte, string) {
		raw, _ := json.Marshal(map[string]any{
			"version": ver, "channel": ch,
			"url": base + "/Ferry-" + ver + ".exe", "sha256": hex.EncodeToString(sum[:]), "size": len(payload),
		})
		return raw, base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	}

	type feedReply struct {
		status int
		ver    string
		badSig bool
	}
	var alphaRep, betaRep, stableRep atomic.Pointer[feedReply]
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".exe") {
			_, _ = w.Write(payload)
			return
		}
		var rep *feedReply
		ch := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/"), ".json")
		switch ch {
		case "alpha":
			rep = alphaRep.Load()
		case "beta":
			rep = betaRep.Load()
		case "stable":
			rep = stableRep.Load()
		default:
			http.NotFound(w, r)
			return
		}
		if rep.status != http.StatusOK {
			w.WriteHeader(rep.status)
			return
		}
		raw, sig := makeSigned(rep.ver, ch, srv.URL)
		if rep.badSig {
			sig = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
		}
		w.Header().Set("X-Ferry-Signature", sig)
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	prevVer := release.Version
	release.Version = "1.1.0-alpha.1"
	t.Cleanup(func() { release.Version = prevVer })

	newSess := func() *Session {
		s, _ := emptySession()
		s.SetUpdateSource(&UpdateSource{
			ManifestURL:      srv.URL + "/stable.json",
			BetaManifestURL:  srv.URL + "/beta.json",
			AlphaManifestURL: srv.URL + "/alpha.json",
			PublicKey:        pub,
			Client:           srv.Client(),
			StageDir:         filepath.Join(t.TempDir(), "updates"),
		})
		return s
	}

	// 1. Alpha up to date, stable older, no beta published yet (404) -> cleanly up to date.
	alphaRep.Store(&feedReply{status: 200, ver: "1.1.0-alpha.1"})
	betaRep.Store(&feedReply{status: 404})
	stableRep.Store(&feedReply{status: 200, ver: "1.0.0"})
	info, err := newSess().System().CheckUpdate(context.Background(), "alpha")
	if err != nil || info.Available {
		t.Fatalf("expected cleanly up-to-date when beta feed is 404, got %+v err=%v", info, err)
	}

	// 2. Newer alpha available while beta is 404 -> selects newer alpha.
	alphaRep.Store(&feedReply{status: 200, ver: "1.1.0-alpha.2"})
	info, err = newSess().System().CheckUpdate(context.Background(), "alpha")
	if err != nil || !info.Available || info.Version != "1.1.0-alpha.2" || info.Channel != "alpha" {
		t.Fatalf("expected 1.1.0-alpha.2, got %+v err=%v", info, err)
	}

	// 3. Higher beta available -> alpha channel upgrades smoothly to beta.
	betaRep.Store(&feedReply{status: 200, ver: "1.1.0-beta.1"})
	info, err = newSess().System().CheckUpdate(context.Background(), "alpha")
	if err != nil || !info.Available || info.Version != "1.1.0-beta.1" || info.Channel != "beta" {
		t.Fatalf("expected 1.1.0-beta.1, got %+v err=%v", info, err)
	}

	// 4. Higher stable available -> alpha channel upgrades smoothly to stable.
	stableRep.Store(&feedReply{status: 200, ver: "1.1.0"})
	info, err = newSess().System().CheckUpdate(context.Background(), "alpha")
	if err != nil || !info.Available || info.Version != "1.1.0" || info.Channel != "stable" {
		t.Fatalf("expected 1.1.0 stable, got %+v err=%v", info, err)
	}

	// 5. Fail-closed: alpha itself 404 or 503 must error, never report up-to-date.
	stableRep.Store(&feedReply{status: 200, ver: "1.0.0"})
	betaRep.Store(&feedReply{status: 404})
	for _, code := range []int{404, 503} {
		alphaRep.Store(&feedReply{status: code})
		if _, err := newSess().System().CheckUpdate(context.Background(), "alpha"); err == nil {
			t.Fatalf("expected error when alpha feed returned HTTP %d", code)
		}
	}

	// 6. Fail-closed: intermediate beta returning 503 or bad signature must error.
	alphaRep.Store(&feedReply{status: 200, ver: "1.1.0-alpha.1"})
	betaRep.Store(&feedReply{status: 503})
	if _, err := newSess().System().CheckUpdate(context.Background(), "alpha"); err == nil {
		t.Fatal("expected error when intermediate beta feed returned HTTP 503")
	}
	betaRep.Store(&feedReply{status: 200, ver: "1.1.0-beta.1", badSig: true})
	if _, err := newSess().System().CheckUpdate(context.Background(), "alpha"); err == nil {
		t.Fatal("expected error when intermediate beta feed had invalid signature")
	}

	// 7. Switching from alpha to stable retires previously staged alpha artifact.
	alphaRep.Store(&feedReply{status: 200, ver: "1.1.0-alpha.2"})
	betaRep.Store(&feedReply{status: 404})
	stableRep.Store(&feedReply{status: 200, ver: "1.0.0"})
	s := newSess()
	if _, err := s.System().CheckUpdate(context.Background(), "alpha"); err != nil {
		t.Fatal(err)
	}
	if err := s.System().ApplyUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if info, err := s.System().CheckUpdate(context.Background(), "stable"); err != nil || info.Available {
		t.Fatalf("expected stable current after switching from alpha, got %+v err=%v", info, err)
	}
	if err := s.System().InstallUpdate(context.Background()); err == nil {
		t.Fatal("switching to stable left staged alpha update authorized")
	}
}
