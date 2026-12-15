package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/spec"
)

const (
	omhyLink   = "hy2://secret@edge.example:443?require-pqc=1#OMH"
	xrayLink   = "vless://" + subsUUID + "@cdn.example.com:443?security=tls&type=xhttp&path=%2Fxh&mode=auto#XHTTP"
	nativeLink = "hy2://secret@edge.example:443#Native"
)

func bridgeFixture(t *testing.T, links ...string) (*Session, *remoteFixture, []Node) {
	t.Helper()
	s, remote := emptySession()
	if _, err := s.Subs().AddFromText(t.Context(), "mixed", strings.Join(links, "\n")); err != nil {
		t.Fatal(err)
	}
	_, nodes, _ := s.Services()
	list, err := nodes.List(t.Context())
	if err != nil || len(list.Nodes) != len(links) {
		t.Fatalf("nodes = %v, err = %v", list.Nodes, err)
	}
	return s, remote, list.Nodes
}

func TestBridgeUnavailableBeforeSelectionStartupOrProbe(t *testing.T) {
	for _, tc := range []struct{ link, name string }{{omhyLink, "oh-my-hysteria"}, {xrayLink, "Xray"}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, remote, list := bridgeFixture(t, tc.link, nativeLink)
			s.remote = &fakeExitRemote{remoteFixture: remote}
			core, nodes, _ := s.Services()
			id := list[0].ID
			wire, _ := json.Marshal(list)
			if strings.Count(string(wire), `"bridgeMissing":true`) != 1 || list[0].NeedsBridge == "" {
				t.Errorf("missing bridge flag: %s", wire)
			}
			requireError := func(err error) {
				t.Helper()
				if err == nil || !strings.Contains(err.Error(), tc.name) || !strings.Contains(err.Error(), strings.ToLower(tc.name)+".exe") || !strings.Contains(err.Error(), "代理与入站") {
					t.Errorf("missing actionable bridge error: %v", err)
				}
			}
			requireError(core.SelectNode(ctx, "proxy", id))
			if s.selected["proxy"] != "" {
				t.Error("selection persisted")
			}
			_, err := nodes.InspectExit(ctx, " "+id+" ")
			requireError(err)
			err = core.Start(ctx)
			requireError(err)
			if remote.starts != 0 || err == nil || !strings.Contains(err.Error(), list[0].Name) || !strings.Contains(err.Error(), "切换") {
				t.Fatalf("unexpected startup %d: %v", remote.starts, err)
			}
			if err := core.SelectNode(ctx, "proxy", list[1].ID); err != nil {
				t.Fatal(err)
			}
			if err := core.Start(ctx); err != nil || remote.selections["proxy"] != list[1].ID {
				t.Fatalf("mixed startup: %v, %v", remote.selections, err)
			}
			requireError(core.SelectNode(ctx, "proxy", id))
			if remote.selections["proxy"] != list[1].ID || s.selected["proxy"] != list[1].ID {
				t.Error("rejected choice changed live or saved selection")
			}
		})
	}
}

func TestBridgeLegacySelectionCanSwitchAwayAndStartDirect(t *testing.T) {
	ctx := t.Context()
	s, remote, list := bridgeFixture(t, nativeLink, omhyLink)
	core, _, _ := s.Services()
	s.config.Groups = []spec.Group{{ID: "primary", Name: "Main", Type: "select", Members: []string{list[0].ID, list[1].ID}}, {ID: "other", Name: "Other", Type: "select", Members: []string{list[1].ID}}}
	s.selected = map[string]string{"primary": list[1].ID}
	if err := core.Start(ctx); err == nil || remote.starts != 0 {
		t.Fatal("legacy selection bypassed startup guard")
	}
	if err := core.SetMode(ctx, "direct"); err != nil {
		t.Fatal(err)
	}
	if err := core.Start(ctx); err != nil || remote.selections["primary"] != list[1].ID {
		t.Fatalf("direct startup: %v, %v", remote.selections, err)
	}
	if err := core.SelectNode(ctx, "primary", list[0].ID); err != nil || remote.selections["primary"] != list[0].ID {
		t.Fatalf("cannot leave disabled bridge: %v", err)
	}
	if err := core.SetMode(ctx, "global"); err != nil {
		t.Fatal(err)
	}
	if err := core.Restart(ctx); err != nil {
		t.Fatalf("secondary group blocked primary startup: %v", err)
	}
}

func TestBridgeGuardMatchesValidatedNumericPorts(t *testing.T) {
	for _, port := range []string{"443.0", "4.43e2"} {
		t.Run(port, func(t *testing.T) {
			s, remote := emptySession()
			core, nodes, _ := s.Services()
			ctx := t.Context()
			config := fmt.Sprintf(`{"nodes":[{"id":"omh","tag":"Edge","outbound":{"type":"oh-my-hysteria","server":"edge.example","server_port":%s,"password":"pw","tls":{"enabled":true}}}]}`, port)
			if err := core.Configure(ctx, config); err != nil {
				t.Fatal(err)
			}
			list, err := nodes.List(ctx)
			if err != nil || len(list.Nodes) != 1 || list.Nodes[0].Port != 443 || !list.Nodes[0].BridgeMissing {
				t.Errorf("validated port lost its bridge in the node list: %+v, %v", list, err)
			}
			if err := core.SelectNode(ctx, "proxy", "omh"); err == nil || !strings.Contains(err.Error(), "oh-my-hysteria") {
				t.Errorf("missing selection guard: %v", err)
			}
			if err := core.Start(ctx); err == nil || !strings.Contains(err.Error(), "oh-my-hysteria") || remote.starts != 0 {
				t.Errorf("missing startup guard: %v", err)
			}
		})
	}
}

func TestBridgeFallbackMatchesStartupForObsoleteSelections(t *testing.T) {
	for _, group := range []string{"proxy", "custom"} {
		t.Run(group, func(t *testing.T) {
			s, remote, list := bridgeFixture(t, omhyLink, nativeLink)
			if group == "custom" {
				s.config.Groups = []spec.Group{{ID: group, Name: "Main", Type: "select", Members: []string{list[0].ID, list[1].ID}}}
			}
			s.selected = map[string]string{group: "removed"}
			core, nodes, _ := s.Services()
			view, err := nodes.List(t.Context())
			if err != nil || len(view.Groups) != 1 || view.Groups[0].Selected != list[0].ID || !view.Nodes[0].Selected || !view.Nodes[0].BridgeMissing {
				t.Errorf("overview did not flag the effective default: %+v, %v", view, err)
			}
			if err := core.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "oh-my-hysteria") || remote.starts != 0 {
				t.Fatalf("unavailable fallback started: %v", err)
			}
			if s.selected[group] != "removed" {
				t.Fatal("reading or rejecting a selection changed the saved preference")
			}
		})
	}
}

func TestEnabledBridgeAllowsUseAndOmitsWarning(t *testing.T) {
	ctx := t.Context()
	s, remote := emptySession()
	s.remote = &fakeExitRemote{remoteFixture: remote}
	core, nodes, settings := s.Services()
	v, err := settings.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "oh-my-hysteria.exe"), SHA256: strings.Repeat("b", 64)}
	if err := settings.Set(ctx, v); err != nil {
		t.Fatal(err)
	}
	sub, err := s.Subs().AddFromText(ctx, "mixed", omhyLink+"\n"+xrayLink)
	if err != nil || len(sub.Warnings) != 1 || !strings.Contains(sub.Warnings[0], "Xray") {
		t.Fatalf("warnings = %q, err=%v", sub.Warnings, err)
	}
	list, err := nodes.List(ctx)
	if err != nil || len(list.Nodes) != 2 {
		t.Fatalf("list: %v", err)
	}
	first := list.Nodes[0]
	raw, _ := json.Marshal(first)
	if strings.Contains(string(raw), "bridgeMissing") || first.NeedsBridge != "omhy" {
		t.Fatalf("enabled: %s", raw)
	}
	if err := core.SelectNode(ctx, "proxy", first.ID); err != nil {
		t.Fatal(err)
	}
	if err := core.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if info, err := nodes.InspectExit(ctx, first.ID); err != nil || info.NodeID != first.ID {
		t.Fatalf("probe %v, err=%v", info, err)
	}
}

func TestBridgeImportWarningsFollowSourceOnRefresh(t *testing.T) {
	ctx := t.Context()
	contents := strings.Join([]string{omhyLink, strings.Replace(omhyLink, "443", "8443", 1), xrayLink, nativeLink}, "\n")
	check := func(sub Subscription, err error) {
		t.Helper()
		w := strings.Join(sub.Warnings, " ")
		if err != nil || sub.NodeCount != 4 || strings.Count(w, "oh-my-hysteria") != 1 || strings.Count(w, "Xray") != 1 || !strings.Contains(w, "设置") || strings.Contains(w, "secret") {
			t.Errorf("warnings %q, count=%d, err=%v", w, sub.NodeCount, err)
		}
	}
	path := filepath.Join(t.TempDir(), "sub.txt")
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	local, _ := emptySession()
	check(local.Subs().AddFromFile(ctx, path))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, contents) }))
	defer server.Close()
	s, _ := emptySession()
	sub, err := s.Subs().AddFromURL(ctx, "mixed", server.URL, false)
	check(sub, err)
	if err := s.Subs().Update(ctx, sub.ID); err != nil {
		t.Fatal(err)
	}
	list, err := s.Subs().List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("subscriptions: %v", err)
	}
	check(list[0], nil)
	s.config.OMHYBridge.Enabled = true
	list, err = s.Subs().List(ctx)
	if err != nil || len(list) != 1 || len(list[0].Warnings) != 2 || !strings.Contains(strings.Join(list[0].Warnings, " "), "HTTP") || strings.Contains(strings.Join(list[0].Warnings, " "), "oh-my-hysteria") {
		t.Fatalf("warnings after enabling bridge: %v, err=%v", list, err)
	}
}

func TestBundledOMHYAutoModeDisableAndCustomOverride(t *testing.T) {
	origLookup := omhyBundledLookup
	origDirs := omhySearchDirs
	t.Cleanup(func() {
		omhyBundledLookup = origLookup
		omhySearchDirs = origDirs
	})

	bundledDir := t.TempDir()
	bundledPath := filepath.Join(bundledDir, "oh-my-hysteria.exe")
	omhySearchDirs = func() []string { return []string{bundledDir} }
	omhyBundledLookup = func(dirs ...string) (string, bool) {
		if len(dirs) > 0 && dirs[0] == bundledDir {
			return bundledPath, true
		}
		return "", false
	}

	ctx := t.Context()
	s, remote := emptySession()
	s.remote = &fakeExitRemote{remoteFixture: remote}
	core, nodes, settings := s.Services()

	// 1. Default/auto mode with bundled OMHY present: ready out of the box!
	view, err := settings.Get(ctx)
	if err != nil || !view.OMHYBundledReady {
		t.Fatalf("expected OMHYBundledReady=true, got %+v err=%v", view, err)
	}
	sub, err := s.Subs().AddFromText(ctx, "mixed", omhyLink+"\n"+xrayLink)
	if err != nil || len(sub.Warnings) != 1 || !strings.Contains(sub.Warnings[0], "Xray") {
		t.Fatalf("bundled OMHY should suppress OMHY warning, got warnings=%q err=%v", sub.Warnings, err)
	}
	list, err := nodes.List(ctx)
	if err != nil || len(list.Nodes) != 2 || list.Nodes[0].BridgeMissing || !list.Nodes[1].BridgeMissing {
		t.Fatalf("bundled OMHY node should not be missing: %+v err=%v", list.Nodes, err)
	}
	omhyID := list.Nodes[0].ID
	if err := core.SelectNode(ctx, "proxy", omhyID); err != nil {
		t.Fatalf("SelectNode with bundled OMHY failed: %v", err)
	}
	if err := core.Start(ctx); err != nil {
		t.Fatalf("Start with bundled OMHY failed: %v", err)
	}
	if info, err := nodes.InspectExit(ctx, omhyID); err != nil || info.NodeID != omhyID {
		t.Fatalf("InspectExit with bundled OMHY failed: %+v err=%v", info, err)
	}

	// 2. Submitting Settings.Get (with read-only OMHYBundledReady=true) back to Settings.Set succeeds and does not persist OMHYBundledReady.
	view.OMHYBridge = spec.XrayBridgeConfig{Disabled: true}
	if err := settings.Set(ctx, view); err != nil {
		t.Fatalf("explicitly disabling bundled OMHY failed: %v", err)
	}
	if s.settings.OMHYBundledReady {
		t.Fatal("read-only OMHYBundledReady must not be persisted in session settings")
	}
	list, err = nodes.List(ctx)
	if err != nil || !list.Nodes[0].BridgeMissing {
		t.Fatalf("explicitly disabled OMHY must mark bridgeMissing: %+v err=%v", list.Nodes, err)
	}
	if err := core.SelectNode(ctx, "proxy", omhyID); err == nil {
		t.Fatal("SelectNode succeeded while OMHY explicitly disabled")
	}

	// 3. Reject conflicting Enabled && Disabled.
	bad := view
	bad.OMHYBridge = spec.XrayBridgeConfig{Enabled: true, Disabled: true, BinaryPath: bundledPath, SHA256: strings.Repeat("a", 64)}
	if err := settings.Set(ctx, bad); err == nil {
		t.Fatal("accepted Enabled && Disabled OMHYBridge")
	}

	// 4. Custom override works and re-enables OMHY.
	custom := spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "custom-omhy.exe"), SHA256: strings.Repeat("c", 64)}
	view.OMHYBridge = custom
	if err := settings.Set(ctx, view); err != nil {
		t.Fatalf("custom OMHY override failed: %v", err)
	}
	if list, err = nodes.List(ctx); err != nil || list.Nodes[0].BridgeMissing {
		t.Fatalf("custom override should clear bridgeMissing: %+v err=%v", list.Nodes, err)
	}

	// 5. Clearing back to {} re-activates bundled auto-mode; missing bundled falls back to missing.
	view.OMHYBridge = spec.XrayBridgeConfig{}
	if err := settings.Set(ctx, view); err != nil {
		t.Fatalf("resetting to auto mode failed: %v", err)
	}
	if list, err = nodes.List(ctx); err != nil || list.Nodes[0].BridgeMissing {
		t.Fatalf("resetting to auto mode should re-enable bundled OMHY: %+v err=%v", list.Nodes, err)
	}
	omhyBundledLookup = func(...string) (string, bool) { return "", false }
	if v2, err := settings.Get(ctx); err != nil || v2.OMHYBundledReady {
		t.Fatalf("expected OMHYBundledReady=false when binary absent, got %+v err=%v", v2, err)
	}
	if list, err = nodes.List(ctx); err != nil || !list.Nodes[0].BridgeMissing {
		t.Fatalf("missing bundled binary must fall back to bridgeMissing: %+v err=%v", list.Nodes, err)
	}
}
