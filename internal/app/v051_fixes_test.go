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

	"ferry/internal/ipc"
	"ferry/internal/spec"
)

func TestNEWP03TCPLatencySkipsUDPAndDetourAndPruneOnlyRemovesHTTPTimeouts(t *testing.T) {
	ctx := context.Background()
	sess := NewSession(&remoteFixture{})
	core, nodes, _ := sess.Services()

	nHy2, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "HK-Hy2-Hop",
		OutboundJSON: `{"type":"hysteria2","server":"198.51.100.1","server_ports":["20000:30000"],"password":"secret","tls":{"enabled":true,"server_name":"hy2.example.com"}}`,
	})
	if err != nil {
		t.Fatalf("SaveNode hy2: %v", err)
	}
	nTCP, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "Dead-TCP",
		OutboundJSON: `{"type":"socks","server":"127.0.0.1","server_port":1,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode tcp: %v", err)
	}
	nChained, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "US-Residential",
		Detour:       nHy2.ID,
		OutboundJSON: `{"type":"socks","server":"198.51.100.9","server_port":1080,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode chained: %v", err)
	}

	// Testing only UDP + chained nodes in TCP mode returns a clear hint and does not mark timeout.
	if _, err := core.LatencyTestWithMode(ctx, []string{nHy2.ID, nChained.ID}, "tcp"); err == nil {
		t.Fatal("expected clear error when all selected nodes are pure UDP or chained in TCP mode")
	}
	// Mixed batch: only nTCP is probed; nHy2 and nChained keep idle status.
	delays, err := core.LatencyTestWithMode(ctx, []string{nHy2.ID, nTCP.ID, nChained.ID}, "tcp")
	if err != nil {
		t.Fatalf("mixed TCP test: %v", err)
	}
	if _, probedHy2 := delays[nHy2.ID]; probedHy2 {
		t.Fatalf("hysteria2 node must not be TCP-probed: %+v", delays)
	}
	if _, probedChain := delays[nChained.ID]; probedChain {
		t.Fatalf("chained detour node must not be TCP-probed: %+v", delays)
	}

	// PruneTimedOut must NOT delete nodes whose timeout came only from TCP mode.
	pruned, err := nodes.PruneTimedOut(ctx)
	if err != nil || pruned.Removed != 0 {
		t.Fatalf("PruneTimedOut must not remove TCP-only timeouts, got %+v err=%v", pruned, err)
	}
	list, _ := nodes.List(ctx)
	if len(list.Nodes) != 3 {
		t.Fatalf("expected all 3 nodes preserved, got %d", len(list.Nodes))
	}

	// HTTP-verified timeout IS eligible for pruning.
	sess.markLatency([]string{nTCP.ID}, map[string]int{nTCP.ID: -1})
	pruned, err = nodes.PruneTimedOut(ctx)
	if err != nil || pruned.Removed != 1 {
		t.Fatalf("expected 1 HTTP-verified timeout pruned, got %+v err=%v", pruned, err)
	}
}

func TestNEWP04SubFilterIsLosslessReversibleAndDoesNotStackPrefix(t *testing.T) {
	ctx := context.Background()
	sess := NewSession(&remoteFixture{})
	subs := sess.Subs()
	_, nodes, _ := sess.Services()

	raw := strings.Join([]string{
		"socks://user:pass@hk1.example.com:1080#HK-01",
		"socks://user:pass@us1.example.com:1080#US-01",
		"socks://user:pass@jp1.example.com:1080#JP-01",
	}, "\n")
	sub, err := subs.AddFromText(ctx, "测试订阅", raw)
	if err != nil {
		t.Fatalf("AddFromText: %v", err)
	}

	// Filter down to HK only with prefix [A].
	if err := subs.SetFilter(ctx, sub.ID, SubFilter{IncludeRegex: "HK", RenamePrefix: "[A] "}); err != nil {
		t.Fatalf("SetFilter #1: %v", err)
	}
	list, _ := nodes.List(ctx)
	if len(list.Nodes) != 1 || list.Nodes[0].Tag != "[A] HK-01" {
		t.Fatalf("expected 1 node '[A] HK-01', got %+v", list.Nodes)
	}

	// Change prefix to [B] and clear IncludeRegex -> must restore US/JP and NOT stack "[B] [A] ".
	if err := subs.SetFilter(ctx, sub.ID, SubFilter{RenamePrefix: "[B] "}); err != nil {
		t.Fatalf("SetFilter #2: %v", err)
	}
	list2, _ := nodes.List(ctx)
	if len(list2.Nodes) != 3 {
		t.Fatalf("expected all 3 original nodes restored, got %d", len(list2.Nodes))
	}
	for _, n := range list2.Nodes {
		if strings.Contains(n.Tag, "[A]") || !strings.HasPrefix(n.Tag, "[B] ") {
			t.Fatalf("expected non-stacked prefix '[B] ', got %q", n.Tag)
		}
	}

	// Clear filter completely -> original tags restored.
	if err := subs.SetFilter(ctx, sub.ID, SubFilter{}); err != nil {
		t.Fatalf("SetFilter clear: %v", err)
	}
	list3, _ := nodes.List(ctx)
	if len(list3.Nodes) != 3 || list3.Nodes[0].Tag != "HK-01" {
		t.Fatalf("expected original tag 'HK-01' restored, got %+v", list3.Nodes)
	}
}

func TestNEWP17SubsUpdateHealsDanglingRuleAndDetourRefsAndSetAliasReconfigures(t *testing.T) {
	ctx := context.Background()
	body := "socks://user:pass@hk1.example.com:1080#HK-01\nsocks://user:pass@us1.example.com:1080#US-01\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	remote := &remoteFixture{state: ipc.State{Status: "running"}}
	sess := NewSession(remote)
	subs := sess.Subs()
	_, nodes, _ := sess.Services()
	rules := sess.Rules()

	sub, err := subs.AddFromURL(ctx, "机场", srv.URL+"/sub", false)
	if err != nil {
		t.Fatalf("AddFromURL: %v", err)
	}
	list, _ := nodes.List(ctx)
	var usID string
	for _, n := range list.Nodes {
		if n.Tag == "US-01" {
			usID = n.ID
		}
	}
	// Reference US-01 from a rule and a manual node's Detour.
	if _, err := rules.Save(ctx, spec.Rule{Name: "OpenAI", Enabled: true, Network: "any", Action: "proxy", TargetID: usID, Hosts: []string{"openai.com"}}); err != nil {
		t.Fatalf("Save rule: %v", err)
	}
	if _, err := nodes.SaveNode(ctx, NodeInput{Tag: "Landing", Detour: usID, OutboundJSON: `{"type":"socks","server":"198.51.100.50","server_port":1080,"version":"5"}`}); err != nil {
		t.Fatalf("SaveNode landing: %v", err)
	}

	// Upstream removes US-01; Subs.Update must heal references instead of failing!
	body = "socks://user:pass@hk1.example.com:1080#HK-01\n"
	if err := subs.Update(ctx, sub.ID); err != nil {
		t.Fatalf("Subs.Update should heal dangling refs, got err: %v", err)
	}
	updatedSubs, _ := subs.List(ctx)
	if len(updatedSubs[0].Warnings) == 0 {
		t.Fatalf("expected warning about healed dangling refs, got none")
	}

	// Dynamic group + SetAlias must trigger core reconfigure when membership changes.
	if _, err := nodes.SaveGroup(ctx, Group{Name: "VIP组", Type: "select", MatchRegex: "VIP"}); err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}
	startsBefore := remote.starts
	listAfter, _ := nodes.List(ctx)
	var hkID string
	for _, n := range listAfter.Nodes {
		if n.Tag == "HK-01" {
			hkID = n.ID
		}
	}
	if err := nodes.SetAlias(ctx, hkID, "HK-VIP"); err != nil {
		t.Fatalf("SetAlias: %v", err)
	}
	if remote.starts <= startsBefore {
		t.Fatalf("expected SetAlias changing dynamic group membership to reconfigure running core (starts before=%d after=%d)", startsBefore, remote.starts)
	}
}

type recordingSelectRemote struct {
	*remoteFixture
	selects map[string]string
}

func (r *recordingSelectRemote) SelectNode(_ context.Context, group, node string) error {
	if r.selects == nil {
		r.selects = map[string]string{}
	}
	r.selects[group] = node
	return nil
}

func TestNEWP14StartSyncsDefaultSelectGroupToOverrideCacheDB(t *testing.T) {
	ctx := context.Background()
	remote := &recordingSelectRemote{remoteFixture: &remoteFixture{}}
	sess := NewSession(remote)
	core, nodes, _ := sess.Services()

	n1, err := nodes.SaveNode(ctx, NodeInput{Tag: "First", OutboundJSON: `{"type":"socks","server":"198.51.100.1","server_port":1080,"version":"5"}`})
	if err != nil {
		t.Fatal(err)
	}
	_, err = nodes.SaveNode(ctx, NodeInput{Tag: "Second", OutboundJSON: `{"type":"socks","server":"198.51.100.2","server_port":1080,"version":"5"}`})
	if err != nil {
		t.Fatal(err)
	}
	// Even when s.selected is empty, Core.Start must explicitly select First (Members[0]) to override stale cache.db.
	if err := core.Start(ctx); err != nil {
		t.Fatalf("Core.Start: %v", err)
	}
	if remote.selects["proxy"] != n1.ID {
		t.Fatalf("expected explicit SelectNode(proxy, %s) on Start, got %+v", n1.ID, remote.selects)
	}
}

func TestNEWP15BetaChannelPicksHigherStableRelease(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("setup"))
	makeManifest := func(ver, ch, srvURL string) ([]byte, string) {
		raw, _ := json.Marshal(map[string]any{
			"version": ver, "channel": ch,
			"url": srvURL + "/Ferry-" + ver + ".exe", "sha256": hex.EncodeToString(sum[:]), "size": 5,
		})
		return raw, base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw))
	}
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/beta.json":
			raw, sig := makeManifest("99.0.0-beta.1", "beta", srv.URL)
			w.Header().Set("X-Ferry-Signature", sig)
			_, _ = w.Write(raw)
		case "/stable.json":
			raw, sig := makeManifest("99.0.0", "stable", srv.URL)
			w.Header().Set("X-Ferry-Signature", sig)
			_, _ = w.Write(raw)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s, _ := emptySession()
	s.SetUpdateSource(&UpdateSource{
		ManifestURL:     srv.URL + "/stable.json",
		BetaManifestURL: srv.URL + "/beta.json",
		PublicKey:       pub,
		Client:          srv.Client(),
		StageDir:        filepath.Join(t.TempDir(), "updates"),
	})
	info, err := s.System().CheckUpdate(context.Background(), "beta")
	if err != nil || !info.Available || info.Version != "99.0.0" {
		t.Fatalf("expected beta channel to pick higher stable 99.0.0 over 99.0.0-beta.1, got %+v err=%v", info, err)
	}
}

type stubShutdownProxy struct {
	disabled atomic.Bool
}

func (p *stubShutdownProxy) Enable(int) error               { return nil }
func (p *stubShutdownProxy) Disable() error                 { p.disabled.Store(true); return nil }
func (p *stubShutdownProxy) Status() (bool, string, error)  { return !p.disabled.Load(), "", nil }

func TestNEWP110RestoreSystemProxyDoesNotBlockOnSessionMutex(t *testing.T) {
	sess := NewSession(&remoteFixture{})
	proxy := &stubShutdownProxy{}
	sess.SetProxyController(proxy)
	// Hold Session.mu as if an IPC reconfigure is in flight during WM_ENDSESSION.
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if err := sess.RestoreSystemProxy(); err != nil {
		t.Fatalf("RestoreSystemProxy: %v", err)
	}
	if !proxy.disabled.Load() {
		t.Fatal("expected RestoreSystemProxy to disable proxy while Session.mu is held")
	}
}

func TestV060SubscriptionMetadataHeadersAndContentDisposition(t *testing.T) {
	ctx := context.Background()
	announceB64 := "base64:" + base64.StdEncoding.EncodeToString([]byte("维护通知：今晚 23:00 升级香港线路"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename*=UTF-8''%E6%9E%81%E9%80%9F%E6%9C%BA%E5%9C%BA.yaml`)
		w.Header().Set("profile-web-page-url", "https://portal.airport.example/dashboard")
		w.Header().Set("support-url", "https://t.me/airport_support")
		w.Header().Set("announce", announceB64)
		_, _ = w.Write([]byte("socks://user:pass@hk1.example.com:1080#HK-01\n"))
	}))
	defer srv.Close()

	sess := NewSession(&remoteFixture{})
	sub, err := sess.Subs().AddFromURL(ctx, "", srv.URL+"/sub", false)
	if err != nil {
		t.Fatalf("AddFromURL: %v", err)
	}
	if sub.Name != "极速机场" {
		t.Fatalf("expected Content-Disposition UTF-8 filename '极速机场', got %q", sub.Name)
	}
	if sub.WebPageURL != "https://portal.airport.example/dashboard" {
		t.Fatalf("expected WebPageURL preserved, got %q", sub.WebPageURL)
	}
	if sub.SupportURL != "https://t.me/airport_support" {
		t.Fatalf("expected SupportURL preserved, got %q", sub.SupportURL)
	}
	if !strings.Contains(sub.Announce, "升级香港线路") {
		t.Fatalf("expected base64 announce decoded, got %q", sub.Announce)
	}
	// Unsafe javascript:/localhost URLs must be rejected silently to empty string.
	badHeaders := http.Header{}
	badHeaders.Set("profile-web-page-url", "javascript:alert(1)")
	badHeaders.Set("support-url", "http://127.0.0.1:8080/admin")
	meta := subscriptionMetadata(badHeaders, srv.URL+"/sub", "Ferry/0.6.0", false, 24)
	if meta.WebPageURL != "" || meta.SupportURL != "" {
		t.Fatalf("expected unsafe portal/support URLs to be stripped, got %+v", meta)
	}
}

func TestV060PreviewPackWarnsOnDuplicateDNSServerID(t *testing.T) {
	ctx := context.Background()
	sess := NewSession(&remoteFixture{})
	sess.config.DNS.Servers = []spec.DNSServer{
		{ID: "corp-dns", Name: "Corp", Address: "udp://10.0.0.53", Detour: "direct"},
	}
	packJSON := `{"format":"ferry-pack-v1","name":"CorpPack","dnsServers":[{"id":"corp-dns","name":"Imported Corp","address":"udp://10.0.0.54","detour":"direct"}]}`
	preview, err := sess.Rules().PreviewPack(ctx, packJSON)
	if err != nil {
		t.Fatalf("PreviewPack: %v", err)
	}
	foundWarn := false
	for _, w := range preview.Warnings {
		if strings.Contains(w, "同 ID") {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected duplicate DNS server ID warning in preview, got %+v", preview.Warnings)
	}
}
