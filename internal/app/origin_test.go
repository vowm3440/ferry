package app

import (
	"context"
	"encoding/json"
	"ferry/internal/spec"
	"ferry/internal/store"
	"path/filepath"
	"slices"
	"testing"
)

func TestFirstSubscriptionPreservesWorkshopAssets(t *testing.T) {
	ctx := context.Background()
	s, _ := emptySession()
	_, n, _ := s.Services()
	manual, err := n.SaveNode(ctx, NodeInput{Tag: "Manual", OutboundJSON: `{"type":"socks","server":"192.0.2.1","server_port":1080}`})
	if err != nil {
		t.Fatal(err)
	}
	g, err := n.SaveGroup(ctx, Group{Name: "My group", Type: "select", Members: []string{manual.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		added, err := s.Subs().AddFromText(ctx, "feed", "socks5://192.0.2.2:1080#feed")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(s.config.Nodes, func(v spec.Node) bool { return v.ID == manual.ID }) || findSpecGroup(s.config.Groups, g.ID).ID == "" {
			t.Fatal("first subscription erased manual assets")
		}
		if err = s.Subs().Remove(ctx, added.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFirstSubscriptionRetainsExplicitProxyRuleDependency(t *testing.T) {
	s, _ := emptySession()
	c, _, _ := s.Services()
	cfg := spec.Default()
	cfg.Nodes = []spec.Node{{ID:"hop",Tag:"Hop",Outbound:json.RawMessage(`{"type":"socks","server":"192.0.2.8","server_port":1080}`)}}
	cfg.Groups = []spec.Group{{ID:"proxy",Name:"Exact",Type:"select",Members:[]string{"hop"}}}
	raw, _ := json.Marshal(cfg)
	ctx := context.Background()
	if err := c.Configure(ctx, string(raw)); err != nil {t.Fatal(err)}
	if _, err := s.Rules().Save(ctx,spec.Rule{Name:"Explicit",Enabled:true,Network:"any",Action:"proxy",TargetID:"proxy",Hosts:[]string{"work.example"}}); err!=nil{t.Fatal(err)}
	if _, err := s.Subs().AddFromText(ctx,"Feed","socks5://192.0.2.9:1080#New");err!=nil{t.Fatal(err)}
	if g:=findSpecGroup(s.config.Groups,"proxy");g.ID==""||!slices.Equal(g.Members,[]string{"hop"}){t.Fatal("user's explicit named proxy dependency removed")}
}

func TestMixedDeveloperAssetsKeepOnlyDependenciesAndExplicitEdits(t *testing.T) {
	ctx := context.Background()
	s, _ := emptySession()
	core, nodes, _ := s.Services()
	cfg := spec.Default()
	for _, id := range []string{"hop", "landing", "edited", "example"} {
		cfg.Nodes = append(cfg.Nodes, spec.Node{ID: id, Tag: id, Outbound: json.RawMessage(`{"type":"socks","server":"192.0.2.8","server_port":1080}`)})
	}
	cfg.Groups = []spec.Group{{ID: "via-hop", Name: "via-hop", Type: "select", Members: []string{"hop"}}, {ID: "old", Name: "example", Type: "select", Members: []string{"example"}}}
	cfg.Nodes[1].Detour = "via-hop"
	raw, _ := json.Marshal(cfg)
	if e := core.Configure(ctx, string(raw)); e != nil {
		t.Fatal(e)
	}
	if e := nodes.SetAlias(ctx, "edited", "Mine"); e != nil {
		t.Fatal(e)
	}
	g, e := nodes.SaveGroup(ctx, Group{Name: "User", Type: "select", Members: []string{"landing"}})
	if e != nil {
		t.Fatal(e)
	}
	db := store.New(filepath.Join(t.TempDir(), "state.dat"))
	s.storage = db
	if e = s.commit(s.snapshot()); e != nil {
		t.Fatal(e)
	}
	s, e = NewPersistentSession(&remoteFixture{}, db)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Subs().AddFromText(ctx, "feed", "socks5://192.0.2.14:1080#New"); e != nil {
		t.Fatal(e)
	}
	if len(s.config.Nodes) != 4 || len(s.config.Groups) != 2 || findSpecGroup(s.config.Groups, g.ID).ID == "" || findSpecGroup(s.config.Groups, "via-hop").ID == "" {
		t.Fatalf("incorrect retained dependency closure: %+v %+v", s.config.Nodes, s.config.Groups)
	}
	if slices.ContainsFunc(s.config.Nodes, func(n spec.Node) bool { return n.ID == "example" }) {
		t.Fatal("unreferenced developer node survived")
	}
	if !slices.ContainsFunc(s.config.Nodes, func(n spec.Node) bool { return n.ID == "edited" && n.Alias == "Mine" }) {
		t.Fatal("workshop edit lost")
	}
}

func TestDeveloperProxyNamedGroupIsNotPinnedByBuiltinDefaultRoute(t *testing.T) {
	ctx := context.Background()
	s, _ := emptySession()
	core, _, _ := s.Services()
	cfg := spec.Default()
	cfg.Nodes = []spec.Node{{ID: "old", Tag: "demo", Outbound: json.RawMessage(`{"type":"socks","server":"192.0.2.5","server_port":1080}`)}}
	cfg.Groups = []spec.Group{{ID: "proxy", Name: "Example", Type: "select", Members: []string{"old"}}}
	raw, _ := json.Marshal(cfg)
	if e := core.Configure(ctx, string(raw)); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Subs().AddFromText(ctx, "feed", "socks5://192.0.2.10:1080#New"); e != nil {
		t.Fatal(e)
	}
	if len(s.config.Groups) != 0 || len(s.config.Nodes) != 1 {
		t.Fatal("generic builtin default kept developer-only group")
	}
}

func TestUnknownV1OwnershipIsConservative(t *testing.T) {
	ctx := context.Background()
	old, _ := configured(t)
	state := old.snapshot()
	obj := map[string]any{}
	raw, _ := json.Marshal(state)
	_ = json.Unmarshal(raw, &obj)
	obj["version"] = 1
	delete(obj, "developerAssets")
	delete(obj, "declarations")
	raw, _ = json.Marshal(obj)
	db := store.New(filepath.Join(t.TempDir(), "state.dat"))
	if e := db.Save(raw); e != nil {
		t.Fatal(e)
	}
	s, e := NewPersistentSession(&remoteFixture{}, db)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Subs().AddFromText(ctx, "feed", "socks5://192.0.2.3:1080#new"); e != nil {
		t.Fatal(e)
	}
	if len(s.config.Nodes) != 2 {
		t.Fatal("legacy unknown-origin node discarded")
	}
}
