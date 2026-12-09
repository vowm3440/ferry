package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ferry/internal/convert"
	"ferry/internal/spec"
	"ferry/internal/store"
)

func legacySourceNode(id, tag string) spec.Node {
	return spec.Node{ID: id, Tag: tag, Outbound: json.RawMessage(`{"type":"socks","server":"relay.example","server_port":1080}`)}
}

func legacySource(id string, raw, active []spec.Node, filter SubFilter) savedSubscription {
	return savedSubscription{View: Subscription{ID: id, Name: id, Filter: filter, NodeCount: len(active)},
		NodeIDs: nodeIDs(active), RawNodes: raw, Filter: filter, URL: "https://feed.example/list"}
}

func openLegacySources(t *testing.T, cfg spec.RunSpec, subs ...savedSubscription) (*Session, *store.File) {
	t.Helper()
	mustRef(t, cfg.Validate())
	state := NewSession(&remoteFixture{}).snapshot()
	state.Config, state.Subs, state.Version = cfg, subs, 1
	raw, err := json.Marshal(state)
	mustRef(t, err)
	f := store.New(filepath.Join(t.TempDir(), "state.dat"))
	mustRef(t, f.Save(raw))
	s, err := NewPersistentSession(&remoteFixture{}, f)
	mustRef(t, err)
	return s, f
}

func TestLegacyFilteredDuplicateKeepsActiveOwnerAndBothSources(t *testing.T) {
	ctx := context.Background()
	a, hop, spare := legacySourceNode("one", "A"), legacySourceNode("hop", "Hop A"), legacySourceNode("two", "B")
	otherHop := hop
	otherHop.Tag, otherHop.Alias = "Hop B", "My active hop"
	cfg := spec.Default()
	cfg.Nodes = []spec.Node{a, otherHop, spare}
	s, disk := openLegacySources(t, cfg,
		legacySource("source-a", []spec.Node{a, hop}, []spec.Node{a}, SubFilter{ExcludeRegex: "Hop"}),
		legacySource("source-b", []spec.Node{otherHop, spare}, []spec.Node{otherHop, spare}, SubFilter{}))
	check := func() {
		t.Helper()
		if !slices.Equal(s.subs[0].nodeIDs, []string{"one"}) || !slices.Equal(s.subs[1].nodeIDs, []string{"hop", "two"}) ||
			len(s.subs[0].rawNodes) != 2 || s.subs[0].rawNodes[1].Tag != "Hop A" ||
			len(s.subs[1].rawNodes) != 2 || s.config.Nodes[1].Alias != "My active hop" || len(s.config.Nodes) != 3 {
			t.Fatal("legacy overlap lost a source, active override or owner")
		}
	}
	check()
	mustRef(t, s.Subs().SetFilter(ctx, "source-a", SubFilter{}))
	check()
	for _, feed := range []struct {
		id  string
		raw []spec.Node
	}{
		{"source-a", []spec.Node{a, hop}},
		{"source-b", []spec.Node{otherHop, spare}},
	} {
		mustRef(t, s.Subs().applyUpdate(ctx, feed.id, s.revision, "", convert.Result{Nodes: feed.raw}, nil))
		check()
	}
	s, err := NewPersistentSession(&remoteFixture{}, disk)
	mustRef(t, err)
	check()
	mustRef(t, s.Subs().Remove(ctx, "source-a"))
	if !slices.Equal(nodeIDs(s.config.Nodes), []string{"hop", "two"}) || s.config.Nodes[0].Alias != "My active hop" {
		t.Fatal("deleting the shadowed source deleted its active sibling's node")
	}
}

func TestLegacyArchiveWithMoreDeclaredThanRunnableNodes(t *testing.T) {
	ctx := context.Background()
	rawA, rawB := make([]spec.Node, 800), make([]spec.Node, 600)
	for i := range rawA {
		rawA[i] = legacySourceNode(fmt.Sprintf("a%d", i), "Archived")
	}
	rawA[0].Tag = "First"
	for i := range rawB {
		rawB[i] = legacySourceNode(fmt.Sprintf("b%d", i), "Visible")
	}
	cfg := spec.Default()
	cfg.Nodes = append(slices.Clone(rawA[:1]), rawB...)
	cfg.Groups = []spec.Group{{ID: "all", Name: "All", Type: "select", MatchRegex: ".", Members: nodeIDs(cfg.Nodes)}}
	s, disk := openLegacySources(t, cfg, legacySource("a", rawA, rawA[:1], SubFilter{IncludeRegex: "^First$"}), legacySource("b", rawB, rawB, SubFilter{}))
	_, nodes, settings := s.Services()
	mustRef(t, settings.SetTheme(ctx, "light"))
	s, err := NewPersistentSession(&remoteFixture{}, disk)
	mustRef(t, err)
	_, nodes, _ = s.Services()
	mustRef(t, nodes.SetFavorite(ctx, "a799", true))
	mustRef(t, nodes.SetAlias(ctx, "a799", "Hidden edit"))
	_, err = nodes.SaveGroup(ctx, Group{ID: "edited", Name: "Edited while filtered", Type: "select", Members: []string{"a799", "b0"}})
	mustRef(t, err)
	_, err = s.Rules().Save(ctx, spec.Rule{ID: "hidden-route", Name: "Hidden rule", Network: "any", Action: "proxy", Enabled: true, TargetID: "a799", Hosts: []string{"hidden.example"}})
	mustRef(t, err)
	if len(s.subs[0].rawNodes) != 800 || len(s.subs[1].rawNodes) != 600 || len(s.config.Nodes) != 601 ||
		len(findSpecGroup(s.config.Groups, "all").Members) != 601 {
		t.Fatal("archive was truncated to the runtime node limit")
	}
	mustRef(t, s.config.Validate())
	before, err := disk.Load()
	mustRef(t, err)
	rev := s.revision
	if err = s.Subs().SetFilter(ctx, "a", SubFilter{}); err == nil {
		t.Fatal("released more than 1024 effective nodes")
	}
	after, err := disk.Load()
	mustRef(t, err)
	if rev != s.revision || !bytes.Equal(before, after) || len(s.config.Nodes) != 601 {
		t.Fatal("failed full release changed the active or stored archive")
	}
	mustRef(t, s.Subs().SetFilter(ctx, "b", SubFilter{ExcludeRegex: ".*"}))
	mustRef(t, s.Subs().SetFilter(ctx, "a", SubFilter{}))
	mustRef(t, s.config.Validate())
	if len(s.config.Nodes) != 800 || s.config.Nodes[799].Alias != "Hidden edit" || !s.favorites["a799"] {
		t.Fatal("hidden source was not recoverable after capacity was available")
	}
}

func TestRefreshHonorsDeletedSourceWhenNewGraphReferencesIt(t *testing.T) {
	ctx := context.Background()
	s, err := NewPersistentSession(&remoteFixture{}, &memoryStorage{})
	mustRef(t, err)
	base := `{"outbounds":[{"type":"socks","tag":"Hop","server":"one.example","server_port":1080},{"type":"socks","tag":"Spare","server":"two.example","server_port":1080},{"type":"selector","tag":"Remote","outbounds":["Spare"]}]}`
	initial, err := convert.ParseText(base)
	mustRef(t, err)
	sub, err := s.Subs().add(ctx, "Source", initial, "https://feed.example/list", "", Subscription{})
	mustRef(t, err)
	_, nodes, _ := s.Services()
	mustRef(t, nodes.RemoveNode(ctx, initial.Nodes[0].ID))
	fresh := `{"outbounds":[{"type":"socks","tag":"Hop","server":"new.example","server_port":1080},{"type":"socks","tag":"Spare","server":"two.example","server_port":1080},{"type":"socks","tag":"Exit","server":"three.example","server_port":1080,"detour":"Hop"},{"type":"selector","tag":"Remote","outbounds":["Hop","DIRECT"]}]}`
	parsed, err := convert.ParseText(fresh)
	mustRef(t, err)
	for range 2 {
		mustRef(t, s.Subs().applyUpdate(ctx, sub.ID, s.revision, fresh, parsed, nil))
		s, err = NewPersistentSession(&remoteFixture{}, s.storage)
		mustRef(t, err)
		mustRef(t, s.config.Validate())
		if !slices.Equal(nodeIDs(s.config.Nodes), []string{initial.Nodes[1].ID}) ||
			len(s.subs[0].rawNodes) != 3 || len(s.subs[0].rawGroups) != 1 ||
			!slices.Contains(s.subs[0].rawGroups[0].Members, parsed.Nodes[0].ID) ||
			s.config.Groups[0].Members[0] != "__block" {
			t.Fatal("refresh revived a deleted hop, stripped the raw baseline or widened its route")
		}
	}
	_, nodes, _ = s.Services()
	mustRef(t, nodes.SetDetour(ctx, parsed.Nodes[2].ID, ""))
	if len(s.config.Nodes) != 2 {
		t.Fatal("user could not explicitly release the blocked dependent")
	}
}

func TestLegacyHiddenBodiesFitWithinOriginalArchiveBudget(t *testing.T) {
	ctx := context.Background()
	cfg := spec.Default()
	var sources []savedSubscription
	body := json.RawMessage(`{"type":"socks","server":"relay.example","server_port":1080,"password":"` + strings.Repeat("x", 6000) + `"}`)
	for _, key := range []string{"a", "b", "c"} {
		raw := make([]spec.Node, 400)
		for i := range raw {
			raw[i] = spec.Node{ID: fmt.Sprintf("%s%d", key, i), Tag: "Hidden", Outbound: body}
		}
		raw[0].Tag = "First"
		sources = append(sources, legacySource(key, raw, raw[:1], SubFilter{IncludeRegex: "^First$"}))
		cfg.Nodes = append(cfg.Nodes, raw[0])
	}
	s, disk := openLegacySources(t, cfg, sources...)
	_, _, settings := s.Services()
	mustRef(t, settings.SetTheme(ctx, "light"))
	s, err := NewPersistentSession(&remoteFixture{}, disk)
	mustRef(t, err)
	for _, sub := range s.subs {
		if len(sub.rawNodes) != 400 || !bytes.Equal(sub.rawNodes[399].Outbound, body) {
			t.Fatal("hidden source payload changed during migration")
		}
	}
	if err := s.Subs().SetFilter(ctx, "a", SubFilter{}); err == nil || len(s.config.Nodes) != 3 {
		t.Fatal("release exceeding the 8 MiB state budget changed the archive")
	}
}

func TestDynamicGroupExplicitBlockSurvivesFailedReleaseAndRestart(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	core, nodes, _ := f.Services()
	_, err := nodes.SaveGroup(ctx, Group{ID: "auto", Name: "Auto", Type: "select", MatchRegex: "^Hop$"})
	mustRef(t, err)
	f.filter(t)
	list, err := nodes.List(ctx)
	mustRef(t, err)
	auto := list.Groups[slices.IndexFunc(list.Groups, func(g Group) bool { return g.ID == "auto" })]
	wire, err := json.Marshal(auto)
	mustRef(t, err)
	if !bytes.Contains(wire, []byte(`"implicitBlock":true`)) {
		t.Fatal("UI cannot pin the temporary block choice")
	}
	mustRef(t, core.SelectNode(ctx, "auto", "__block"))
	before, err := json.Marshal(f.snapshot())
	mustRef(t, err)
	f.storage = failingStorage{}
	if err := f.Subs().SetFilter(ctx, f.sub, SubFilter{}); err == nil {
		t.Fatal("failed filter save reported success")
	}
	after, err := json.Marshal(f.snapshot())
	mustRef(t, err)
	if !bytes.Equal(before, after) || desiredSelections(f.config, f.selected)["auto"] != "__block" {
		t.Fatal("rejected release modified explicit block")
	}
	f.Session = restoreFilteredSession(t, f, "restart")
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
	f.Session = restoreFilteredSession(t, f, "restart")
	g := findSpecGroup(f.config.Groups, "auto")
	if g.Members[0] != "__block" || !slices.Contains(g.Members, f.hop) || f.selected["auto"] != "__block" {
		t.Fatal("newly matched nodes replaced a deliberate block choice")
	}
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{IncludeRegex: ".*"}))
	core, _, _ = f.Services()
	mustRef(t, core.SelectNode(ctx, "auto", f.hop))
	f.Session = restoreFilteredSession(t, f, "restart")
	if f.selected["auto"] != f.hop {
		t.Fatal("a new choice was lost after leaving an explicit block")
	}
}

func TestPinnedDynamicBlockDoesNotSilentlyDropAMatchingNodeAtLimit(t *testing.T) {
	ctx := context.Background()
	s := NewSession(&remoteFixture{})
	raw := make([]spec.Node, spec.MaxNodes)
	for i := range raw {
		raw[i] = legacySourceNode(fmt.Sprintf("n%d", i), "Node")
	}
	sub, err := s.Subs().add(ctx, "large", convert.Result{Nodes: raw}, "", "", Subscription{})
	mustRef(t, err)
	core, nodes, _ := s.Services()
	_, err = nodes.SaveGroup(ctx, Group{ID: "every", Name: "Every node", Type: "select", MatchRegex: "."})
	mustRef(t, err)
	mustRef(t, s.Subs().SetFilter(ctx, sub.ID, SubFilter{ExcludeRegex: "."}))
	mustRef(t, core.SelectNode(ctx, "every", "__block"))
	before, err := json.Marshal(s.snapshot())
	mustRef(t, err)
	if err := s.Subs().SetFilter(ctx, sub.ID, SubFilter{}); err == nil {
		t.Fatal("1025-member group dropped a matching exit to pass validation")
	}
	after, err := json.Marshal(s.snapshot())
	mustRef(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("invalid projection disturbed the blocked selection")
	}
}
