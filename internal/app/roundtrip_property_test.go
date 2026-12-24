package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ferry/internal/netmon"
	"ferry/internal/spec"
)

// TestRoundTripPropertyPartialViewsPreserveCoreState enforces Engineering Rule #1:
// partial view mutations (Settings.Set, EvaluateScene, ImportPack) must never
// silently zero out unexposed RunSpec fields (Tun.Enabled, non-intranet DNS rules,
// static Hosts, node Aliases/Detours, dynamic regex groups, or pinned rules).
func TestRoundTripPropertyPartialViewsPreserveCoreState(t *testing.T) {
	ctx := context.Background()
	remote := &remoteFixture{}
	session := NewSession(remote)
	_, nodes, settings := session.Services()
	rules := session.Rules()

	// Seed rich state across every subsystem.
	n1, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "HK-Origin",
		Alias:        "香港专线别名",
		OutboundJSON: `{"type":"socks","server":"198.51.100.10","server_port":1080,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode n1: %v", err)
	}
	n2, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "JP-Landing",
		Alias:        "日本住宅落地",
		Detour:       n1.ID,
		OutboundJSON: `{"type":"socks","server":"198.51.100.11","server_port":1080,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode n2: %v", err)
	}
	grp, err := nodes.SaveGroup(ctx, Group{
		Name:           "香港故障转移",
		Type:           "fallback",
		MatchRegex:     `(?i)HK|香港`,
		IntervalMin:    3,
		Tolerance:      5000,
		InterruptExist: true,
	})
	if err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}

	// Enable TUN directly on core config to simulate active System.SetTun(true).
	session.mu.Lock()
	session.config.Inbound.Tun.Enabled = true
	session.mu.Unlock()

	cfg, err := settings.Get(ctx)
	if err != nil {
		t.Fatalf("Settings.Get: %v", err)
	}
	cfg.DNS.Servers = []spec.DNSServer{
		{ID: "corp-dns", Name: "公司内网", Address: "udp://10.0.0.53", Detour: "direct", IsIntranet: true},
	}
	cfg.DNS.Rules = []spec.DNSRule{
		{ID: "dns-preset-cn", Name: "国内域名", Enabled: true, Domains: []string{"*.cn"}, Server: "direct"},
		{ID: "dns-corp", Name: "公司内网", Enabled: true, Domains: []string{"*.corp"}, Server: "corp-dns"},
	}
	cfg.DNS.Hosts = []spec.HostEntry{
		{Domain: "github.com", IPs: []string{"140.82.114.4"}},
	}
	cfg.DNS.FakeIPFilter = []string{"*.weixin.qq.com", "time.windows.com"}
	cfg.AdFiltering = &spec.AdFilteringConfig{Mode: "optimal", Categories: []string{}, AllowDomains: []string{"safe.example"}, CustomBlockDomains: []string{"ads.example"}, CustomLists: []spec.AdFilterList{{ID: "saved-list", Name: "Saved list", URL: "https://example.com/ads.txt", Enabled: false}}}
	cfg.Tun.DNSMode = "native"
	cfg.AutoStartCore = true
	cfg.BlockQUIC = true
	cfg.BlockWebRTC = true
	cfg.DefaultInterface = "WLAN"
	bridge := spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "oh-my-hysteria.exe"), SHA256: strings.Repeat("ab", 32)}
	cfg.OMHYBridge = bridge
	cfg.GitHubMirror = "https://ghfast.top/"
	disableIntranet := false
	cfg.AutoSceneEnabled = true
	cfg.Scenes = []NetworkScene{
		{
			ID:                "sc-home",
			Name:              "回家",
			Enabled:           true,
			SSIDs:             []string{"Home-WiFi"},
			EnableIntranetDNS: &disableIntranet,
		},
	}
	if err := settings.Set(ctx, cfg); err != nil {
		t.Fatalf("Settings.Set: %v", err)
	}
	checkBridge := func(step string) {
		t.Helper()
		v, err := settings.Get(ctx)
		session.mu.Lock()
		defer session.mu.Unlock()
		if err != nil || v.OMHYBridge != bridge || session.config.OMHYBridge != bridge {
			t.Fatalf("%s lost OMHY bridge settings: %v", step, err)
		}
	}
	checkBridge("Settings.Set")
	assertAdFiltering := func(step string) {
		t.Helper()
		session.mu.Lock()
		defer session.mu.Unlock()
		ad := session.config.AdFiltering
		if ad == nil || ad.Mode != "optimal" || ad.Categories == nil || len(ad.AllowDomains) != 1 || ad.AllowDomains[0] != "safe.example" || len(ad.CustomBlockDomains) != 1 || ad.CustomBlockDomains[0] != "ads.example" || len(ad.CustomLists) != 1 || ad.CustomLists[0].ID != "saved-list" {
			t.Fatalf("%s lost ad filtering config: %+v", step, ad)
		}
	}
	assertAdFiltering("Settings.Set")

	// Property 1: Settings.Set preserved Tun.Enabled, Aliases, Detours, Dynamic Fallback Group, Hosts, Mirror.
	session.mu.Lock()
	if !session.config.Inbound.Tun.Enabled {
		session.mu.Unlock()
		t.Fatal("Settings.Set zeroed Inbound.Tun.Enabled")
	}
	if session.config.Nodes[0].Alias != "香港专线别名" || session.config.Nodes[1].Detour != n1.ID {
		session.mu.Unlock()
		t.Fatalf("Settings.Set corrupted node metadata: %+v", session.config.Nodes)
	}
	if len(session.config.Groups) != 1 || session.config.Groups[0].ID != grp.ID || session.config.Groups[0].Type != "fallback" {
		session.mu.Unlock()
		t.Fatalf("Settings.Set corrupted groups: %+v", session.config.Groups)
	}
	if len(session.config.DNS.Hosts) != 1 || session.config.DNS.Hosts[0].Domain != "github.com" {
		session.mu.Unlock()
		t.Fatalf("Settings.Set lost DNS.Hosts: %+v", session.config.DNS.Hosts)
	}
	if !session.config.Route.BlockQUIC || !session.config.Route.BlockWebRTC || session.config.Route.DefaultInterface != "WLAN" || session.config.Inbound.Tun.DNSMode != "native" || len(session.config.DNS.FakeIPFilter) != 2 {
		session.mu.Unlock()
		t.Fatalf("Settings.Set lost v0.7.0 route/tun/fakeip-filter settings: route=%+v tun=%+v filter=%+v", session.config.Route, session.config.Inbound.Tun, session.config.DNS.FakeIPFilter)
	}
	session.mu.Unlock()

	// Property 1b: Settings.SetTheme updates only Theme and never touches RunSpec.
	if err := settings.SetTheme(ctx, "dark"); err != nil {
		t.Fatalf("Settings.SetTheme: %v", err)
	}
	if err := settings.SetTheme(ctx, "neon"); err == nil {
		t.Fatal("Settings.SetTheme accepted invalid theme")
	}
	afterTheme, _ := settings.Get(ctx)
	checkBridge("Settings.SetTheme")
	if afterTheme.Theme != "dark" {
		t.Fatalf("Settings.SetTheme did not persist theme: got %q", afterTheme.Theme)
	}
	session.mu.Lock()
	if !session.config.Inbound.Tun.Enabled || len(session.config.DNS.Hosts) != 1 {
		session.mu.Unlock()
		t.Fatal("Settings.SetTheme mutated RunSpec")
	}
	session.mu.Unlock()

	// Property 2: EvaluateScene(EnableIntranetDNS=false) disables ONLY corp DNS rule, never dns-preset-cn or Hosts.
	fp := netmon.NetworkFingerprint{SSID: "Home-WiFi", Hash: "fp-home-1"}
	if _, err := session.EvaluateScene(ctx, fp, true); err != nil {
		t.Fatalf("EvaluateScene: %v", err)
	}
	gotCfg, _ := settings.Get(ctx)
	checkBridge("EvaluateScene")
	assertAdFiltering("EvaluateScene")
	for _, dr := range gotCfg.DNS.Rules {
		if dr.ID == "dns-preset-cn" && !dr.Enabled {
			t.Fatal("EvaluateScene(EnableIntranetDNS=false) wrongly disabled domestic dns-preset-cn rule")
		}
		if dr.ID == "dns-corp" && dr.Enabled {
			t.Fatal("EvaluateScene(EnableIntranetDNS=false) failed to disable intranet dns-corp rule")
		}
	}
	if len(gotCfg.DNS.Hosts) != 1 {
		t.Fatal("EvaluateScene lost static DNS Hosts")
	}
	if !gotCfg.AutoStartCore {
		t.Fatal("Settings.Set or EvaluateScene lost AutoStartCore")
	}

	// Property 3: ImportPack preserves Tun.Enabled, nodes, aliases, detours, and pinned rules.
	packJSON, err := rules.ExportPack(ctx, "roundtrip-pack", "test")
	if err != nil {
		t.Fatalf("ExportPack: %v", err)
	}
	if _, err := rules.ImportPack(ctx, packJSON, "prepend"); err != nil {
		t.Fatalf("ImportPack: %v", err)
	}
	checkBridge("ImportPack")
	assertAdFiltering("ImportPack")
	// Property 4: OMHYBridge.Disabled survives partial view updates and Settings.Set ignores read-only OMHYBundledReady.
	disabledBridge := spec.XrayBridgeConfig{Disabled: true}
	cfg2, err := settings.Get(ctx)
	if err != nil {
		t.Fatalf("Settings.Get for disabled bridge: %v", err)
	}
	cfg2.OMHYBridge = disabledBridge
	cfg2.OMHYBundledReady = true
	if err := settings.Set(ctx, cfg2); err != nil {
		t.Fatalf("Settings.Set disabled bridge: %v", err)
	}
	if err := settings.SetTheme(ctx, "light"); err != nil {
		t.Fatalf("Settings.SetTheme after disabled bridge: %v", err)
	}
	afterDisabled, err := settings.Get(ctx)
	if err != nil || afterDisabled.OMHYBridge != disabledBridge {
		t.Fatalf("OMHYBridge.Disabled lost across partial view update: %+v err=%v", afterDisabled.OMHYBridge, err)
	}
	session.mu.Lock()
	defer session.mu.Unlock()
	if !session.config.Inbound.Tun.Enabled {
		t.Fatal("ImportPack zeroed Inbound.Tun.Enabled")
	}
	if session.config.OMHYBridge != disabledBridge || session.settings.OMHYBundledReady {
		t.Fatalf("disabled OMHY bridge or read-only bundled flag corrupted: cfg=%+v ready=%v", session.config.OMHYBridge, session.settings.OMHYBundledReady)
	}
	if len(session.config.Nodes) != 2 || session.config.Nodes[1].ID != n2.ID || session.config.Nodes[1].Detour != n1.ID {
		t.Fatalf("ImportPack altered nodes: %+v", session.config.Nodes)
	}
}

// TestRoundTripPropertySubUpdatePreservesAliasesDetoursAndDynamicGroups verifies
// subscription updates retain custom aliases, detours, favorites, and auto-refresh dynamic groups.
func TestRoundTripPropertySubUpdatePreservesAliasesDetoursAndDynamicGroups(t *testing.T) {
	ctx := context.Background()
	body := "socks://u:p@hk-a.example.com:1080#HK-Alpha\nsocks://u:p@jp-b.example.com:1080#JP-Beta\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	session := NewSession(&remoteFixture{})
	session.mu.Lock()
	session.config.AdFiltering = &spec.AdFilteringConfig{Mode: "basic", AllowDomains: []string{"safe.example"}, CustomBlockDomains: []string{"ads.example"}, CustomLists: []spec.AdFilterList{{ID: "saved-list", Name: "Saved list", URL: "https://example.com/ads.txt", Enabled: false}}}
	session.mu.Unlock()
	subs := session.Subs()
	_, nodes, _ := session.Services()

	sub, err := subs.AddFromURL(ctx, "Airport", srv.URL, false)
	if err != nil {
		t.Fatalf("AddFromURL: %v", err)
	}
	list1, _ := nodes.List(ctx)
	if len(list1.Nodes) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(list1.Nodes))
	}
	hkID, jpID := list1.Nodes[0].ID, list1.Nodes[1].ID
	if err := nodes.SetAlias(ctx, hkID, "香港主力节点"); err != nil {
		t.Fatalf("SetAlias: %v", err)
	}
	if err := nodes.SetDetour(ctx, jpID, hkID); err != nil {
		t.Fatalf("SetDetour: %v", err)
	}
	if err := nodes.SetFavorite(ctx, hkID, true); err != nil {
		t.Fatalf("SetFavorite: %v", err)
	}
	dynGrp, err := nodes.SaveGroup(ctx, Group{Name: "自动香港", Type: "select", MatchRegex: "HK|香港"})
	if err != nil {
		t.Fatalf("SaveGroup dynamic: %v", err)
	}

	// Simulate airport changing server IPs (changes content-hash node IDs!) and adding a new HK node.
	body = strings.Join([]string{
		"socks://u:p@hk-a-new.example.com:2080#HK-Alpha",
		"socks://u:p@jp-b-new.example.com:2080#JP-Beta",
		"socks://u:p@hk-c.example.com:1080#HK-Gamma",
	}, "\n")
	if err := subs.Update(ctx, sub.ID); err != nil {
		t.Fatalf("Subs.Update: %v", err)
	}
	session.mu.Lock()
	if ad := session.config.AdFiltering; ad == nil || ad.Mode != "basic" || len(ad.AllowDomains) != 1 || len(ad.CustomBlockDomains) != 1 || len(ad.CustomLists) != 1 || ad.CustomLists[0].ID != "saved-list" {
		session.mu.Unlock()
		t.Fatalf("Subs.Update lost ad filtering config: %+v", ad)
	}
	session.mu.Unlock()

	list2, _ := nodes.List(ctx)
	var newHK, newJP Node
	for _, n := range list2.Nodes {
		if n.Tag == "HK-Alpha" {
			newHK = n
		}
		if n.Tag == "JP-Beta" {
			newJP = n
		}
	}
	if newHK.Alias != "香港主力节点" || !newHK.Favorite {
		t.Fatalf("Subs.Update lost Alias or Favorite: %+v", newHK)
	}
	if newJP.Detour != newHK.ID {
		t.Fatalf("Subs.Update failed to migrate Detour (%s -> %s): %+v", hkID, newHK.ID, newJP)
	}
	var updatedDyn Group
	for _, g := range list2.Groups {
		if g.ID == dynGrp.ID {
			updatedDyn = g
		}
	}
	if len(updatedDyn.Members) != 2 || !slices.Contains(updatedDyn.Members, newHK.ID) {
		t.Fatalf("dynamic group failed to pick up new HK-Gamma on update: %+v", updatedDyn.Members)
	}
}

// TestTunZeroSpuriousRestartOnRouteChatter enforces Engineering Rule #2:
// when TUN is running and both FerryTun adapter and core Snapshot are healthy
// with an unchanged physical network fingerprint, route chatter must cause
// ZERO restarts (RestartCount == 0).
func TestTunZeroSpuriousRestartOnRouteChatter(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	remote := &remoteFixture{}
	session := NewSession(remote)
	_, nodes, _ := session.Services()
	_, _ = nodes.SaveNode(ctx, NodeInput{
		Tag:          "Node-1",
		OutboundJSON: `{"type":"socks","server":"198.51.100.1","server_port":1080,"version":"5"}`,
	})
	session.mu.Lock()
	session.config.Inbound.Tun.Enabled = true
	session.recovery.desired = true
	rt := session.ensureSceneRuntimeLocked()
	stableFP := netmon.NetworkFingerprint{SSID: "Office-5G", Hash: "stable-phys-hash"}
	rt.fingerprintFn = func() netmon.NetworkFingerprint { return stableFP }
	rt.lastFingerprint = stableFP
	session.mu.Unlock()
	session.SetServiceController(&fakeServiceController{installed: true, running: true})
	if err := session.startConfig(ctx, session.config); err != nil {
		t.Fatalf("initial start: %v", err)
	}
	h := session.ensureTunHealer()
	h.mu.Lock()
	h.tunHealthy = func() bool { return true }
	h.mu.Unlock()

	events := make(chan netmon.Event, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		session.consumeNetworkEvents(ctx, events, 20*time.Millisecond, 20*time.Millisecond)
	}()

	// Emit repeated route chatter events with identical physical fingerprint and healthy TUN/core.
	for range 5 {
		events <- netmon.Event{Reason: netmon.ReasonRouteChange, At: time.Now()}
		time.Sleep(35 * time.Millisecond)
	}
	cancel()
	<-done

	if remote.starts != 1 || session.TunHealCount() != 0 {
		t.Fatalf("expected zero spurious restarts (starts=1, healCount=0), got starts=%d healCount=%d", remote.starts, session.TunHealCount())
	}
}

func TestRoundTripFilterRestoresDeclaredReferences(t *testing.T) {
	for _, method := range []string{"restart", "portable", "account"} {
		t.Run(method, func(t *testing.T) {
			ctx := context.Background()
			f := seedDeclarations(t)
			f.filter(t)
			assertHiddenProjection(t, f)
			f.Session = restoreFilteredSession(t, f, method)
			assertHiddenProjection(t, f)
			_, _, settings := f.Services()
			v, err := settings.Get(ctx)
			mustRef(t, err)
			v.Theme = "dark"
			mustRef(t, settings.Set(ctx, v))
			mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
			mustRef(t, f.config.Validate())
			if f.config.Rules[1].TargetID != f.tail || f.config.Inbound.ExtraInbounds[0].Target != f.exit ||
				!f.favorites[f.hop] || f.selected["pick"] != f.hop || f.settings.Scenes[0].PrimaryOutbound != f.hop {
				t.Fatal("declared references did not survive filter, restore and unrelated settings edit")
			}
			if !slices.Equal(nodeIDs(f.config.Nodes), []string{f.hop, f.exit, f.spare, f.tail}) ||
				f.config.Nodes[0].Alias != "My Hop" || f.config.Nodes[1].Detour != f.hop || f.config.Nodes[3].Detour != f.exit {
				t.Fatal("node order, alias or detour chain changed")
			}
			for id, want := range map[string][]string{"only": {f.tail, f.hop}, "pick": {f.exit, f.spare, f.hop}, f.remoteGroup: {f.exit, f.spare, f.hop, f.tail}} {
				if got := findSpecGroup(f.config.Groups, id).Members; !slices.Equal(got, want) {
					t.Errorf("group %s members %v, want %v", id, got, want)
				}
			}
		})
	}
}
