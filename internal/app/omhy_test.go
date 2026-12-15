package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/spec"
)

func TestOMHYNodeDisplayAndUDPOnly(t *testing.T) {
	ctx := t.Context()
	s, _ := emptySession()
	core, nodes, _ := s.Services()
	fixed, err := nodes.SaveNode(ctx, NodeInput{Tag: "fixed", OutboundJSON: `{"type":"oh-my-hysteria","server":"127.0.0.1","server_port":443,"password":"secret","tls":{"enabled":true}}`})
	if err != nil {
		t.Fatal(err)
	}
	hopping, err := nodes.SaveNode(ctx, NodeInput{Tag: "hopping", OutboundJSON: `{"type":"oh-my-hysteria","server":"::1","server_ports":["12345:12500","443:443"],"password":"secret","tls":{"enabled":true}}`})
	if err != nil {
		t.Fatal(err)
	}
	list, err := nodes.List(ctx)
	if err != nil || len(list.Nodes) != 2 {
		t.Fatalf("list: %v, nodes: %d", err, len(list.Nodes))
	}
	for _, n := range list.Nodes {
		if n.NeedsBridge != "omhy" {
			t.Errorf("unexpected bridge %q for %s", n.NeedsBridge, n.Tag)
		}
	}
	detail, err := nodes.Get(ctx, hopping.ID)
	if err != nil || detail.Node.Port != 12345 || strings.Contains(detail.OutboundJSON, `"server_port"`) {
		t.Errorf("hopping display port %d, err=%v", detail.Node.Port, err)
	}
	if err := nodes.SetDetour(ctx, hopping.ID, fixed.ID); err == nil {
		t.Error("OMHY detour accepted")
	}
	if got, err := core.LatencyTestWithMode(ctx, []string{fixed.ID, hopping.ID}, "tcp"); err == nil || !strings.Contains(err.Error(), "HTTP") || len(got) != 0 {
		t.Errorf("UDP-only nodes must prompt for HTTP probe, got %v, %v", got, err)
	}
}

func TestOMHYSettingsAndRuntimeRefresh(t *testing.T) {
	ctx := t.Context()
	s, remote := configured(t)
	store := &inMemoryStore{}
	s.storage = store
	core, _, settings := s.Services()
	want := spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "oh-my-hysteria.exe"), SHA256: strings.Repeat("ab", 32)}
	cfg := s.config.Clone()
	cfg.OMHYBridge = want
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := core.Configure(ctx, string(raw)); err != nil {
		t.Fatal(err)
	}
	current, err := settings.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	view, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(view, &fields) != nil || fields["omhyBridge"] == nil {
		t.Fatal("OMHY missing in the settings view")
	}
	var actual spec.XrayBridgeConfig
	if err := json.Unmarshal(fields["omhyBridge"], &actual); err != nil || actual != want {
		t.Fatalf("bridge settings omitted: %v", err)
	}
	if err := core.Start(ctx); err != nil {
		t.Fatal(err)
	}
	remote.state.StartupDigest = s.config.StartupDigest()
	set := func(v spec.XrayBridgeConfig) error {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		fields["omhyBridge"] = b
		b, err = json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		var next SettingsValue
		if err := json.Unmarshal(b, &next); err != nil {
			t.Fatal(err)
		}
		return settings.Set(ctx, next)
	}
	for _, bad := range []spec.XrayBridgeConfig{
		{Enabled: true, BinaryPath: want.BinaryPath}, {Enabled: true, BinaryPath: "relative.exe", SHA256: want.SHA256},
		{Enabled: true, BinaryPath: want.BinaryPath, SHA256: strings.Repeat("g", 64)},
	} {
		if err := set(bad); err == nil || s.config.OMHYBridge != want || remote.starts != 1 {
			t.Fatal("invalid bridge settings applied")
		}
	}
	want.SHA256 = strings.Repeat("cd", 32)
	input := want
	input.BinaryPath = " " + want.BinaryPath + " "
	input.SHA256 = " " + strings.ToUpper(want.SHA256) + " "
	if err := set(input); err != nil || s.config.OMHYBridge != want || remote.starts != 2 {
		t.Fatalf("pin change must refresh runtime with normalized bridge settings, starts=%d err=%v", remote.starts, err)
	}
	started, err := spec.Decode(remote.data)
	if err != nil || started.OMHYBridge != want || started.XrayBridge.Enabled {
		t.Fatalf("incorrect runtime bridge: %v", err)
	}
	remote.state.StartupDigest = started.StartupDigest()
	if err := set(input); err != nil || remote.starts != 2 {
		t.Fatalf("equivalent settings restarted the core: starts=%d err=%v", remote.starts, err)
	}
	restored, err := NewPersistentSession(&remoteFixture{}, store)
	if err != nil {
		t.Fatal(err)
	}
	_, _, restoredSettings := restored.Services()
	v, err := restoredSettings.Get(ctx)
	if err != nil || v.OMHYBridge != want || restored.config.OMHYBridge != want {
		t.Fatalf("persisted OMHY bridge did not survive reload: %v", err)
	}
}

func TestLegacySettingsPreserveOMHYUnlessExplicitlyCleared(t *testing.T) {
	s, _ := configured(t)
	_, _, settings := s.Services()
	ctx := t.Context()
	v, err := settings.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := spec.XrayBridgeConfig{Enabled: true, BinaryPath: filepath.Join(t.TempDir(), "client.exe"), SHA256: strings.Repeat("a", 64)}
	v.OMHYBridge = want
	if err := settings.Set(ctx, v); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "omhyBridge")
	fields["theme"] = json.RawMessage(`"dark"`)
	save := func() {
		t.Helper()
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		var update SettingsValue
		if err := json.Unmarshal(data, &update); err != nil {
			t.Fatal(err)
		}
		if err := settings.Set(ctx, update); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if s.settings.Theme != "dark" || s.config.OMHYBridge != want || s.settings.OMHYBridge != want {
		t.Fatal("saving a legacy settings view cleared OMHY")
	}
	fields["omhyBridge"] = json.RawMessage(`{}`)
	save()
	if s.config.OMHYBridge != (spec.XrayBridgeConfig{}) {
		t.Fatal("explicit reset ignored")
	}
	for _, data := range []string{`{"omhyBridge":{"unknown":1}}`, `{"unknown":1}`} {
		if json.Unmarshal([]byte(data), &SettingsValue{}) == nil {
			t.Fatal("unknown settings field accepted")
		}
	}
}

func TestDisabledBridgeCannotTimeOutOrBePruned(t *testing.T) {
	s, fixture := configured(t)
	s.remote = &inspectedRemote{remoteFixture: *fixture}
	core, nodes, _ := s.Services()
	ctx := t.Context()
	n, err := nodes.SaveNode(ctx, NodeInput{Tag: "omhy", OutboundJSON: `{"type":"oh-my-hysteria","server":"edge.example","server_port":443,"password":"secret","tls":{"enabled":true}}`})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.LatencyTest(ctx, []string{n.ID}); err == nil || !strings.Contains(err.Error(), "辅核") {
		t.Error("unavailable bridge should prompt to enable it")
	}
	if _, err := core.LatencyTest(ctx, []string{n.ID, "missing"}); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Error("unknown ID ignored")
	}
	got, err := core.LatencyTest(ctx, []string{n.ID, "test"})
	if err != nil || len(got) != 1 || got["test"] != 42 {
		t.Errorf("unexpected HTTP measurements %v, %v", got, err)
	}
	if _, ok := s.inspection.latencies[n.ID]; ok {
		t.Error("recorded disabled placeholder as a measurement")
	}
	s.markLatency([]string{n.ID}, map[string]int{n.ID: -1})
	if r, err := nodes.PruneTimedOut(ctx); err != nil || r.Removed != 0 || r.Skipped != 1 {
		t.Errorf("pruned unavailable bridge: %+v %v", r, err)
	}
	s.config.OMHYBridge.Enabled = true
	if got, err = core.LatencyTest(ctx, []string{n.ID}); err != nil || len(got) != 1 {
		t.Error("enabled bridge not probed")
	}
}

func TestOMHYSharePreservesDetourRejection(t *testing.T) {
	s, _ := emptySession()
	// Even when given a stale, invalid object, ExportNode must not discard
	// the detour to make the remainder look like a usable share link.
	for _, embedded := range []bool{false, true} {
		n := spec.Node{ID: "omhy", Tag: "edge", Detour: "relay", Outbound: json.RawMessage(`{"type":"oh-my-hysteria","server":"edge.example","server_port":443,"password":"secret","tls":{"enabled":true}}`)}
		if embedded {
			n.Detour = ""
			n.Outbound = json.RawMessage(`{"type":"oh-my-hysteria","server":"edge.example","server_port":443,"password":"secret","tls":{"enabled":true},"detour":"relay"}`)
		}
		s.config.Nodes = []spec.Node{n}
		for _, format := range []string{"uri", "base64"} {
			if value, err := s.Subs().ExportNode(t.Context(), n.ID, format); err == nil || value != "" || !strings.Contains(err.Error(), "JSON") {
				t.Errorf("%s dropped OMHY detour (embedded=%t)", format, embedded)
			}
		}
	}
}
