package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"ferry/internal/spec"
)

func TestHotReloadSettingsAndImmediateLanguage(t *testing.T) {
	ctx := context.Background()
	remote := &remoteFixture{}
	s := NewSession(remote)
	core, _, settings := s.Services()
	if _, err := s.Subs().AddFromText(ctx, "init", "socks5://198.51.100.1:1080#JP"); err != nil {
		t.Fatal(err)
	}
	if err := core.Start(ctx); err != nil {
		t.Fatal(err)
	}
	startsBefore := remote.starts

	var hookLang string
	s.SetLanguageHook(func(lang string) { hookLang = lang })
	if err := settings.SetLanguage(ctx, "en-US"); err != nil {
		t.Fatalf("SetLanguage failed while running: %v", err)
	}
	if hookLang != "en-US" || remote.starts != startsBefore {
		t.Fatalf("SetLanguage should persist immediately without restart: lang=%q starts=%d", hookLang, remote.starts)
	}

	cfg, _ := settings.Get(ctx)
	cfg.Theme = "dark"
	if err := settings.Set(ctx, cfg); err != nil {
		t.Fatalf("UI-only Settings.Set failed while running: %v", err)
	}
	if remote.starts != startsBefore {
		t.Fatalf("UI-only change should not restart core: before=%d after=%d", startsBefore, remote.starts)
	}

	cfg.MixedPort = 7895
	if err := settings.Set(ctx, cfg); err != nil {
		t.Fatalf("MixedPort hot reload failed: %v", err)
	}
	if remote.starts != startsBefore+1 {
		t.Fatalf("expected 1 hot reload for MixedPort change, got %d", remote.starts-startsBefore)
	}
}

func TestAddFromURLWithUAAndUpdateReferenceMigrationWhileRunning(t *testing.T) {
	ctx := context.Background()
	var version atomic.Int32
	version.Store(1)
	var seenUA atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA.Store(r.Header.Get("User-Agent"))
		if r.Header.Get("User-Agent") != "Shadowrocket/2.2" {
			http.Error(w, "forbidden ua", http.StatusForbidden)
			return
		}
		if version.Load() == 1 {
			fmt.Fprint(w, "socks5://198.51.100.10:1080#Tokyo\nsocks5://198.51.100.11:1081#Relay\n")
			return
		}
		// Airport rotates IP/port on Tokyo while keeping its Tag.
		fmt.Fprint(w, "socks5://198.51.100.99:2080#Tokyo\nsocks5://198.51.100.11:1081#Relay\n")
	}))
	defer srv.Close()

	remote := &remoteFixture{}
	s := NewSession(remote)
	core, nodesSvc, _ := s.Services()
	sub, err := s.Subs().AddFromURLWithUA(ctx, "Airport", srv.URL+"/sub", true, "Shadowrocket/2.2")
	if err != nil {
		t.Fatalf("AddFromURLWithUA failed: %v (ua=%v)", err, seenUA.Load())
	}
	if sub.UserAgent != "Shadowrocket/2.2" {
		t.Fatalf("expected custom UA persisted, got %q", sub.UserAgent)
	}

	list, _ := nodesSvc.List(ctx)
	var tokyoID, relayID string
	for _, n := range list.Nodes {
		if n.Tag == "Tokyo" {
			tokyoID = n.ID
		}
		if n.Tag == "Relay" {
			relayID = n.ID
		}
	}
	if err := nodesSvc.SetFavorite(ctx, tokyoID, true); err != nil {
		t.Fatal(err)
	}
	if err := nodesSvc.SetDetour(ctx, tokyoID, relayID); err != nil {
		t.Fatal(err)
	}
	if err := core.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := core.SelectNode(ctx, "proxy", tokyoID); err != nil {
		t.Fatal(err)
	}
	// Add a custom group referencing Tokyo.
	s.mu.Lock()
	s.config.Groups = append(s.config.Groups, spec.Group{ID: "my-jp", Name: "MyJP", Type: "select", Members: []string{tokyoID}})
	s.mu.Unlock()

	version.Store(2)
	if err := s.Subs().Update(ctx, sub.ID); err != nil {
		t.Fatalf("Subs.Update failed while running: %v", err)
	}

	listAfter, _ := nodesSvc.List(ctx)
	var newTokyoID string
	for _, n := range listAfter.Nodes {
		if n.Tag == "Tokyo" {
			newTokyoID = n.ID
			if !n.Favorite {
				t.Fatal("expected favorite migrated to updated Tokyo node")
			}
			if n.Detour != relayID {
				t.Fatalf("expected manual detour preserved, got %q", n.Detour)
			}
		}
	}
	if newTokyoID == "" || newTokyoID == tokyoID {
		t.Fatalf("expected rotated Tokyo ID, old=%s new=%s", tokyoID, newTokyoID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selected["proxy"] != newTokyoID {
		t.Fatalf("expected selection migrated to %s, got %q", newTokyoID, s.selected["proxy"])
	}
	if len(s.config.Groups) != 1 || s.config.Groups[0].Members[0] != newTokyoID {
		t.Fatalf("expected custom group member migrated to %s, got %+v", newTokyoID, s.config.Groups)
	}
}
