package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ferry/internal/convert"
	"ferry/internal/spec"
)

const declarationFeed = `{"outbounds":[
{"type":"socks","tag":"Hop","server":"a.example","server_port":1080},
{"type":"socks","tag":"Exit","server":"b.example","server_port":1080},
{"type":"socks","tag":"Spare","server":"c.example","server_port":1080},
{"type":"selector","tag":"Remote","outbounds":["Exit","Spare","Hop"]}]}`

type declarationFixture struct {
	*Session
	store                                    *memoryStorage
	sub, hop, exit, spare, tail, remoteGroup string
}

func mustRef(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func seedDeclarations(t *testing.T) declarationFixture {
	t.Helper()
	ctx := context.Background()
	store := &memoryStorage{}
	s, err := NewPersistentSession(&remoteFixture{}, store)
	mustRef(t, err)
	parsed, err := convert.ParseText(declarationFeed)
	mustRef(t, err)
	sub, err := s.Subs().add(ctx, "Source", parsed, "https://feed.example/list", "", Subscription{})
	mustRef(t, err)
	f := declarationFixture{s, store, sub.ID, parsed.Nodes[0].ID, parsed.Nodes[1].ID, parsed.Nodes[2].ID, "", parsed.Groups[0].ID}
	core, nodes, settings := s.Services()
	mustRef(t, nodes.SetAlias(ctx, f.hop, "My Hop"))
	mustRef(t, nodes.SetFavorite(ctx, f.hop, true))
	mustRef(t, nodes.SetDetour(ctx, f.exit, f.hop))
	tail, err := nodes.SaveNode(ctx, NodeInput{Tag: "Tail", Detour: f.exit, OutboundJSON: `{"type":"socks","server":"d.example","server_port":1080}`})
	mustRef(t, err)
	f.tail = tail.ID
	_, err = nodes.SaveGroup(ctx, Group{ID: "pick", Name: "Picked", Type: "select", Members: []string{f.exit, f.spare, f.hop}})
	mustRef(t, err)
	_, err = nodes.SaveGroup(ctx, Group{ID: "only", Name: "Chain", Type: "select", Members: []string{f.tail, f.hop}})
	mustRef(t, err)
	mustRef(t, core.SelectNode(ctx, "pick", f.hop))
	_, err = s.Rules().Save(ctx, spec.Rule{ID: "by-host", Name: "Host", Network: "any", Hosts: []string{"corp.example"}, Enabled: true, Action: "proxy", TargetID: f.tail})
	mustRef(t, err)
	v, err := settings.Get(ctx)
	mustRef(t, err)
	v.ExtraInbounds = []spec.PortBinding{{ID: "fixed", Name: "Bound", Port: 18881, Enabled: true, Target: f.exit}}
	v.Scenes = []NetworkScene{{ID: "home", Name: "Home", Enabled: true, IsDefault: true, PrimaryOutbound: f.hop}}
	mustRef(t, settings.Set(ctx, v))
	return f
}

func (f declarationFixture) filter(t *testing.T) {
	t.Helper()
	mustRef(t, f.Subs().SetFilter(context.Background(), f.sub, SubFilter{ExcludeRegex: "^Hop$", RenamePrefix: "clean "}))
}

func (f declarationFixture) update(t *testing.T, body string) {
	t.Helper()
	p, err := convert.ParseText(body)
	mustRef(t, err)
	mustRef(t, f.Subs().applyUpdate(context.Background(), f.sub, f.revision, body, p, nil))
}

func assertHiddenProjection(t *testing.T, f declarationFixture) {
	t.Helper()
	cfg := f.config
	mustRef(t, cfg.Validate())
	if !slices.Equal(nodeIDs(cfg.Nodes), []string{f.spare}) {
		t.Errorf("node with hidden transitive detour remained runnable: %v", nodeIDs(cfg.Nodes))
	}
	if m := findSpecGroup(cfg.Groups, "only").Members; !slices.Equal(m, []string{"__block"}) {
		t.Errorf("empty static group exits via %v", m)
	}
	if m := findSpecGroup(cfg.Groups, "pick").Members; !slices.Equal(m, []string{f.spare}) {
		t.Errorf("partially available static group: %v", m)
	}
	if m := findSpecGroup(cfg.Groups, f.remoteGroup).Members; !slices.Equal(m, []string{f.spare}) {
		t.Errorf("remote membership: %v", m)
	}
	if r := cfg.Rules[1]; r.Action != "block" || r.TargetID != "" || !r.Enabled {
		t.Errorf("effective route = %+v", r)
	}
	if b := cfg.Inbound.ExtraInbounds[0]; b.Target != "block" || !b.Enabled {
		t.Errorf("effective inbound = %+v", b)
	}
	if f.selected["pick"] != "" || f.favorites[f.hop] {
		t.Errorf("effective selection/favorite exposed hidden node")
	}
	if v := f.settings.Scenes[0]; v.PrimaryOutbound != f.hop {
		t.Errorf("scene cannot report its unavailable target: %+v", v)
	}
}

func TestFilterHiddenEditsAndDeletesWin(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	f.filter(t)
	core, nodes, settings := f.Services()
	mustRef(t, core.SelectNode(ctx, "pick", f.spare))
	mustRef(t, nodes.SetFavorite(ctx, f.hop, false))
	mustRef(t, nodes.RemoveNode(ctx, f.tail))
	mustRef(t, nodes.SetDetour(ctx, f.exit, ""))
	mustRef(t, nodes.SetAlias(ctx, f.hop, "Changed while hidden"))
	_, err := nodes.SaveGroup(ctx, Group{ID: "pick", Name: "Edited", Type: "select", Members: []string{f.spare}})
	mustRef(t, err)
	mustRef(t, nodes.RemoveGroup(ctx, "only"))
	rules, err := f.Rules().List(ctx)
	mustRef(t, err)
	r := rules[1]
	r.Action, r.TargetID = "block", ""
	_, err = f.Rules().Save(ctx, r)
	mustRef(t, err)
	v, err := settings.Get(ctx)
	mustRef(t, err)
	v.ExtraInbounds[0].Target = "block"
	v.Scenes = nil
	mustRef(t, settings.Set(ctx, v))
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
	mustRef(t, f.config.Validate())
	if f.selected["pick"] != f.spare || f.favorites[f.hop] || f.config.Inbound.ExtraInbounds[0].Target != "block" || f.config.Rules[1].Action != "block" || len(f.settings.Scenes) != 0 {
		t.Fatal("an explicitly changed reference was restored")
	}
	if len(f.config.Nodes) != 3 || f.config.Nodes[0].Alias != "Changed while hidden" || f.config.Nodes[1].Detour != "" {
		t.Errorf("edited or deleted node revived: %+v", f.config.Nodes)
	}
	if m := findSpecGroup(f.config.Groups, "pick").Members; !slices.Equal(m, []string{f.spare}) {
		t.Errorf("stale members restored: %v", m)
	}
	if g := findSpecGroup(f.config.Groups, "only"); g.ID != "" {
		t.Fatal("deleted group returned")
	}
}

func TestFilterRefreshUsesFullSourceIdentityAndCleansTrueDeletions(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	f.filter(t)
	change := strings.Replace(declarationFeed, "a.example", "new.example", 1)
	f.update(t, change)
	parsed, err := convert.ParseText(change)
	mustRef(t, err)
	f.hop, f.remoteGroup = parsed.Nodes[0].ID, parsed.Groups[0].ID
	assertHiddenProjection(t, f)
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
	if !f.favorites[f.hop] || f.selected["pick"] != f.hop || f.config.Nodes[1].Detour != f.hop {
		t.Fatal("unique hidden identity was not migrated on refresh")
	}
	f.filter(t)
	f.update(t, `socks://c.example:1080#Spare`)
	f.update(t, change)
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
	mustRef(t, f.config.Validate())
	if f.favorites[f.hop] || f.selected["pick"] == f.hop || slices.Contains(findSpecGroup(f.config.Groups, "pick").Members, f.hop) || f.settings.Scenes[0].PrimaryOutbound == f.hop {
		t.Fatal("a reference to a truly deleted upstream identity returned")
	}
	if f.config.Rules[1].Action != "block" || f.config.Inbound.ExtraInbounds[0].Target != "block" {
		t.Fatal("real deletion weakened route or inbound")
	}
}

func TestFilterRemovePurgesDeclarationsAndReservesHiddenIdentity(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	f.filter(t)
	duplicate := `{"outbounds":[{"type":"socks","tag":"copy","server":"a.example","server_port":1080},{"type":"socks","tag":"other","server":"e.example","server_port":1080}]}`
	parsed, err := convert.ParseText(duplicate)
	mustRef(t, err)
	if parsed.Nodes[0].ID != f.hop {
		t.Fatal("fixture must duplicate the exact hidden source identity")
	}
	p, err := f.Subs().AddFromText(ctx, "other", duplicate)
	mustRef(t, err)
	if p.NodeCount != 1 {
		t.Fatalf("second subscription claimed first source's hidden node: %d", p.NodeCount)
	}
	mustRef(t, f.Subs().Remove(ctx, f.sub))
	_, err = f.Subs().AddFromText(ctx, "new", duplicate)
	mustRef(t, err)
	mustRef(t, f.config.Validate())
	if f.favorites[f.hop] || f.selected["pick"] == f.hop || slices.Contains(findSpecGroup(f.config.Groups, "pick").Members, f.hop) || f.settings.Scenes[0].PrimaryOutbound == f.hop {
		t.Fatal("removed subscription's references returned")
	}
}

func TestFilterProjectionFailedSaveLeavesStateIntact(t *testing.T) {
	f := seedDeclarations(t)
	before, err := json.Marshal(f.snapshot())
	mustRef(t, err)
	f.storage = failingStorage{}
	if err := f.Subs().SetFilter(context.Background(), f.sub, SubFilter{ExcludeRegex: "Hop"}); err == nil {
		t.Fatal("failed save reported success")
	}
	after, err := json.Marshal(f.snapshot())
	mustRef(t, err)
	if string(before) != string(after) {
		t.Fatal("failed filter save changed live declarations or configuration")
	}
}

func restoreFilteredSession(t *testing.T, f declarationFixture, method string) *Session {
	t.Helper()
	if method == "restart" {
		s, err := NewPersistentSession(&remoteFixture{}, f.store)
		mustRef(t, err)
		return s
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.ferry")
	s := NewSession(&remoteFixture{})
	if method == "portable" {
		mustRef(t, f.System().ExportPortableBackup(ctx, path, "passphrase-2026"))
		mustRef(t, s.System().RestorePortableBackup(ctx, path, "passphrase-2026"))
	} else {
		mustRef(t, f.System().ExportBackup(ctx, path))
		mustRef(t, s.System().RestoreBackup(ctx, path))
	}
	return s
}

func TestStoredHiddenDeclarationsRejectMalformedData(t *testing.T) {
	f := seedDeclarations(t)
	f.filter(t)
	for name, corrupt := range map[string]func(*savedSession){
		"hidden node references missing source": func(v *savedSession) { v.Declarations.HiddenNodes[0] = hiddenNode{Index: 0, SourceID: "missing"} },
		"hidden node has both representations": func(v *savedSession) {
			v.Declarations.HiddenNodes[0] = hiddenNode{Index: 0, SourceID: f.hop, Node: v.Subs[0].RawNodes[0]}
		},
		"shadowed ID outside fragment":      func(v *savedSession) { v.Subs[0].ShadowedNodeIDs = []string{"missing"} },
		"hidden node position":              func(v *savedSession) { v.Declarations.HiddenNodes[0].Index = -1 },
		"missing group owner":               func(v *savedSession) { v.Declarations.Members["missing"] = []string{f.hop} },
		"unknown group member":              func(v *savedSession) { v.Declarations.Members["only"] = []string{"missing"} },
		"unknown selection owner":           func(v *savedSession) { v.Declarations.Selected["missing"] = f.hop },
		"unknown rule owner":                func(v *savedSession) { v.Declarations.RuleTargets["missing"] = f.hop },
		"unavailable flag for missing node": func(v *savedSession) { v.Declarations.Unavailable = map[string]bool{"missing": true} },
		"unsafe hidden source":              func(v *savedSession) { v.Subs[0].RawNodes[0].Outbound = json.RawMessage(`{"type":"unsupported"}`) },
		"duplicate source identity":         func(v *savedSession) { v.Subs[0].RawNodes = append(v.Subs[0].RawNodes, v.Subs[0].RawNodes[0]) },
		"widened effective routing":         func(v *savedSession) { v.Config.Rules[1].Action = "direct" },
	} {
		t.Run(name, func(t *testing.T) {
			v := f.snapshot()
			corrupt(&v)
			raw, err := json.Marshal(v)
			mustRef(t, err)
			if _, err := decodeSession(raw); err == nil {
				t.Fatal("stored an invalid source or declaration")
			}
		})
	}
}

func TestHiddenSourceAmbiguousRenameDoesNotTransferOwnership(t *testing.T) {
	ctx := context.Background()
	s, _ := emptySession()
	p, err := convert.ParseText("socks://one.example:1080#same\nsocks://two.example:1080#same\nsocks://three.example:1080#spare")
	mustRef(t, err)
	sub, err := s.Subs().add(ctx, "feed", p, "https://feed.example/list", "", Subscription{})
	mustRef(t, err)
	_, nodes, _ := s.Services()
	mustRef(t, nodes.SetFavorite(ctx, p.Nodes[0].ID, true))
	mustRef(t, s.Subs().SetFilter(ctx, sub.ID, SubFilter{ExcludeRegex: "same"}))
	raw := "socks://fresh.example:1080#same\nsocks://three.example:1080#spare"
	fresh, err := convert.ParseText(raw)
	mustRef(t, err)
	mustRef(t, s.Subs().applyUpdate(ctx, sub.ID, s.revision, raw, fresh, nil))
	mustRef(t, s.Subs().SetFilter(ctx, sub.ID, SubFilter{}))
	if s.favorites[fresh.Nodes[0].ID] || s.favorites[p.Nodes[0].ID] {
		t.Fatal("ambiguous old names transferred a favorite to another endpoint")
	}
}

func TestExplicitBlockedPlaceholdersSurviveRefresh(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	f.filter(t)
	_, nodes, settings := f.Services()
	list, err := nodes.List(ctx)
	mustRef(t, err)
	index := slices.IndexFunc(list.Groups, func(g Group) bool { return g.ID == "only" })
	if index < 0 || !slices.Equal(list.Groups[index].DeclaredMembers, []string{f.tail, f.hop}) {
		t.Fatal("editor lost declared order of hidden members")
	}
	g := list.Groups[index]
	g.Members = []string{"__block"}
	_, err = nodes.SaveGroup(ctx, g)
	mustRef(t, err)
	rules, err := f.Rules().List(ctx)
	mustRef(t, err)
	if rules[1].TargetID != f.tail {
		t.Fatal("editor lost unavailable target")
	}
	rules[1].Action, rules[1].TargetID = "block", ""
	_, err = f.Rules().Save(ctx, rules[1])
	mustRef(t, err)
	v, err := settings.Get(ctx)
	mustRef(t, err)
	if v.ExtraInbounds[0].Target != f.exit {
		t.Fatal("editor lost unavailable inbound target")
	}
	v.ExtraInbounds[0].Target = "block"
	v.Scenes = nil
	mustRef(t, settings.Set(ctx, v))
	f.update(t, declarationFeed)
	f.Session = restoreFilteredSession(t, f, "restart")
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
	if !slices.Equal(findSpecGroup(f.config.Groups, "only").Members, []string{"__block"}) || f.config.Rules[1].Action != "block" || f.config.Inbound.ExtraInbounds[0].Target != "block" || len(f.settings.Scenes) != 0 {
		t.Fatal("refresh or restart reinstated explicitly discarded declarations")
	}
}

func TestRemovedCrossSubscriptionDetourRemainsUnavailableAcrossRestart(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	body := `{"outbounds":[{"type":"socks","tag":"shared","server":"a.example","server_port":1080},{"type":"socks","tag":"child","server":"second.example","server_port":1080,"detour":"shared"},{"type":"selector","tag":"Other","outbounds":["child","shared"]}]}`
	second, err := f.Subs().AddFromText(ctx, "other", body)
	mustRef(t, err)
	if second.NodeCount != 1 {
		t.Fatal("duplicate shared hop acquired a second owner")
	}
	mustRef(t, f.Subs().Remove(ctx, f.sub))
	restarted, err := NewPersistentSession(&remoteFixture{}, f.store)
	mustRef(t, err)
	if len(restarted.config.Nodes) != 0 {
		t.Fatal("dependent became runnable without its deleted upstream hop")
	}
	mustRef(t, restarted.config.Validate())
	_, err = restarted.Subs().AddFromText(ctx, "replacement", declarationFeed)
	mustRef(t, err)
	if len(restarted.config.Nodes) != 3 {
		t.Fatal("reimporting deleted source revived a missing mandatory detour")
	}
}

func TestHiddenPreferredEgressCannotFallThroughToDirect(t *testing.T) {
	ctx := context.Background()
	for _, members := range [][]string{{"hop", "__direct"}, {"__direct", "hop"}} {
		f := seedDeclarations(t)
		core, nodes, _ := f.Services()
		order := slices.Clone(members)
		order[slices.Index(order, "hop")] = f.hop
		_, err := nodes.SaveGroup(ctx, Group{ID: "guard", Name: "Guard", Type: "select", Members: order})
		mustRef(t, err)
		mustRef(t, core.SelectNode(ctx, "guard", f.hop))
		f.filter(t)
		group := findSpecGroup(f.config.Groups, "guard")
		if group.Members[0] == "__direct" || desiredSelections(f.config, f.selected)["guard"] == "__direct" {
			t.Fatalf("lost selected hop would send traffic direct: %v", group.Members)
		}
		mustRef(t, core.SelectNode(ctx, "guard", "__direct")) // user may deliberately choose direct
		f.Session = restoreFilteredSession(t, f, "restart")
		mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
		if f.selected["guard"] != "__direct" || !slices.Equal(findSpecGroup(f.config.Groups, "guard").Members, order) {
			t.Fatal("explicit subsequent choice or declared order lost")
		}
	}
}

func TestExplicitBlockSelectionWhileFilteredSurvivesClear(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	f.filter(t)
	core, _, _ := f.Services()
	mustRef(t, core.SelectNode(ctx, "only", "__block"))
	f.Session = restoreFilteredSession(t, f, "restart")
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{}))
	if desiredSelections(f.config, f.selected)["only"] != "__block" {
		t.Fatal("a deliberately selected blocked exit reverted to a proxy")
	}
}

func TestFilterCannotStopRunningCoreWhenLastDetourIsHidden(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	core, _, _ := f.Services()
	mustRef(t, core.Start(ctx))
	if err := f.Subs().SetFilter(ctx, f.sub, SubFilter{IncludeRegex: "^Exit$"}); err == nil {
		t.Fatal("filter disabled the last available exit")
	}
	if core.Status(ctx).Status != "running" || len(f.config.Nodes) != 4 || !f.subs[0].filter.isEmpty() {
		t.Fatal("zero-runnable filter changed the live or stored configuration")
	}
}

func TestHiddenManualNodeEditSurvivesRefreshAndRenamePipeline(t *testing.T) {
	ctx := context.Background()
	f := seedDeclarations(t)
	f.filter(t)
	_, nodes, _ := f.Services()
	_, err := nodes.SaveNode(ctx, NodeInput{ID: f.hop, Tag: "My hop", Alias: "edited", OutboundJSON: `{"type":"socks","server":"override.example","server_port":2000}`})
	mustRef(t, err)
	f.update(t, declarationFeed)
	mustRef(t, f.Subs().SetFilter(ctx, f.sub, SubFilter{RenamePrefix: "feed "}))
	if n := f.config.Nodes[0]; n.Tag != "My hop" || n.Alias != "edited" || !strings.Contains(string(n.Outbound), "override.example") {
		t.Fatal("refresh replaced an explicit node edit")
	}
}

func TestEmptyDynamicGroupRemainsBlockedAcrossSourceChanges(t *testing.T) {
	ctx := context.Background()
	for _, change := range []string{"refresh", "remove"} {
		t.Run(change, func(t *testing.T) {
			f := seedDeclarations(t)
			_, nodes, settings := f.Services()
			mustRef(t, nodes.SetDetour(ctx, f.tail, ""))
			mustRef(t, nodes.SetDetour(ctx, f.exit, ""))
			_, err := nodes.SaveGroup(ctx, Group{ID: "dynamic", Name: "Auto", Type: "select", MatchRegex: "^Hop$"})
			mustRef(t, err)
			_, err = f.Rules().Save(ctx, spec.Rule{ID: "dependent", Name: "Group route", Enabled: true, Network: "any", Action: "proxy", TargetID: "dynamic", Hosts: []string{"r.example"}})
			mustRef(t, err)
			v, err := settings.Get(ctx)
			mustRef(t, err)
			v.ExtraInbounds[0].Target = "dynamic"
			mustRef(t, settings.Set(ctx, v))
			spare, err := f.Subs().AddFromText(ctx, "other", "socks://another.example:1080#Other")
			mustRef(t, err)
			if change == "refresh" {
				f.update(t, "socks://c.example:1080#Spare")
			} else {
				mustRef(t, f.Subs().Remove(ctx, f.sub))
			}
			assertBlock := func() {
				t.Helper()
				mustRef(t, f.config.Validate())
				r := f.config.Rules[slices.IndexFunc(f.config.Rules, func(r spec.Rule) bool { return r.ID == "dependent" })]
				group := findSpecGroup(f.config.Groups, "dynamic")
				if r.TargetID != group.ID || f.config.Inbound.ExtraInbounds[0].Target != group.ID || !slices.Equal(group.Members, []string{"__block"}) {
					t.Fatalf("route or bound port through empty group may go direct: %v", group.Members)
				}
			}
			assertBlock()
			mustRef(t, f.Subs().SetFilter(ctx, spare.ID, SubFilter{RenamePrefix: "edited "}))
			assertBlock()
			mustRef(t, f.Subs().SetFilter(ctx, spare.ID, SubFilter{}))
			assertBlock()
		})
	}
}
