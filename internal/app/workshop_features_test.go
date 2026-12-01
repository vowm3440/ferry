package app

import (
	"context"
	"net"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

type fakeExitRemote struct {
	*remoteFixture
	exitInfo telemetry.ExitInfo
}

func (f *fakeExitRemote) InspectExit(_ context.Context, nodeID string) (telemetry.ExitInfo, error) {
	info := f.exitInfo
	info.NodeID = nodeID
	return info, nil
}

func TestSubFilterDynamicRegexAndFallbackGroups(t *testing.T) {
	ctx := context.Background()
	session := NewSession(&remoteFixture{})
	subs := session.Subs()
	_, nodes, _ := session.Services()

	raw := strings.Join([]string{
		"socks://user:pass@hk1.example.com:1080#HK-01-Fast",
		"socks://user:pass@jp1.example.com:1080#JP-01-Tokyo",
		"socks://user:pass@info.example.com:1080#剩余流量: 99GB",
	}, "\n")
	sub, err := subs.AddFromText(ctx, "主力机场", raw)
	if err != nil {
		t.Fatalf("AddFromText: %v", err)
	}
	if err := subs.SetFilter(ctx, sub.ID, SubFilter{
		ExcludeRegex: "剩余流量|到期",
		RenamePrefix: "[主力] ",
	}); err != nil {
		t.Fatalf("SetFilter: %v", err)
	}
	list, err := nodes.List(ctx)
	if err != nil || len(list.Nodes) != 2 {
		t.Fatalf("expected 2 filtered nodes, got %d (err=%v)", len(list.Nodes), err)
	}
	if !strings.HasPrefix(list.Nodes[0].Name, "[主力] ") {
		t.Fatalf("expected renamed prefix, got %q", list.Nodes[0].Name)
	}

	// Create a dynamic regex fallback group matching HK nodes only.
	grp, err := nodes.SaveGroup(ctx, Group{
		Name:           "香港故障转移",
		Type:           "fallback",
		MatchRegex:     `(?i)HK`,
		IntervalMin:    3,
		InterruptExist: true,
	})
	if err != nil {
		t.Fatalf("SaveGroup dynamic fallback: %v", err)
	}
	if grp.Type != "fallback" || grp.Tolerance != 5000 || len(grp.Members) != 1 {
		t.Fatalf("unexpected dynamic fallback group: %+v", grp)
	}

	// Adding another HK node manually should auto-join the dynamic group!
	added, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "HK-02-Manual",
		Alias:        "香港自建",
		OutboundJSON: `{"type":"socks","server":"198.51.100.9","server_port":1080,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode: %v", err)
	}
	if added.Name != "香港自建" || added.Alias != "香港自建" {
		t.Fatalf("expected alias display name, got %+v", added)
	}
	list2, _ := nodes.List(ctx)
	var updatedGrp Group
	for _, g := range list2.Groups {
		if g.ID == grp.ID {
			updatedGrp = g
		}
	}
	if !slices.Contains(updatedGrp.Members, added.ID) || len(updatedGrp.Members) != 2 {
		t.Fatalf("expected dynamic group to auto-include new HK node, got %+v", updatedGrp.Members)
	}

	// Clone node with detour chain and then remove clone.
	cloned, err := nodes.CloneNode(ctx, added.ID, "HK-02-落地", list.Nodes[0].ID)
	if err != nil {
		t.Fatalf("CloneNode: %v", err)
	}
	if cloned.Detour != list.Nodes[0].ID || cloned.ID == added.ID {
		t.Fatalf("unexpected cloned node: %+v", cloned)
	}
	if err := nodes.RemoveNode(ctx, cloned.ID); err != nil {
		t.Fatalf("RemoveNode: %v", err)
	}
}

func TestFerryPackExportPreviewAndImportWithTLSFragmentAndHosts(t *testing.T) {
	ctx := context.Background()
	session := NewSession(&remoteFixture{})
	_, nodes, settings := session.Services()
	rules := session.Rules()

	_, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "HK-Node",
		OutboundJSON: `{"type":"socks","server":"198.51.100.1","server_port":1080,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode: %v", err)
	}
	_, err = rules.Save(ctx, spec.Rule{
		Name:    "GitHub 直连分片",
		Enabled: true,
		Network: "tcp",
		Action:  "direct_fragment",
		Hosts:   []string{"github.com"},
		Ports:   []string{"443"},
	})
	if err != nil {
		t.Fatalf("Save direct_fragment rule: %v", err)
	}
	cfg, _ := settings.Get(ctx)
	cfg.DNS.Hosts = []spec.HostEntry{{Domain: "github.com", IPs: []string{"140.82.114.4"}}}
	if err := settings.Set(ctx, cfg); err != nil {
		t.Fatalf("Settings.Set with Hosts: %v", err)
	}
	_, err = nodes.SaveGroup(ctx, Group{Name: "自动香港", Type: "urltest", MatchRegex: "HK"})
	if err != nil {
		t.Fatalf("SaveGroup: %v", err)
	}

	packJSON, err := rules.ExportPack(ctx, "开发抗干扰方案", "GitHub 分片 + 静态 Hosts")
	if err != nil {
		t.Fatalf("ExportPack: %v", err)
	}
	if strings.Contains(packJSON, "198.51.100.1") {
		t.Fatalf("pack must never leak node server/credentials: %s", packJSON)
	}

	// Import into a brand-new session.
	session2 := NewSession(&remoteFixture{})
	_, nodes2, settings2 := session2.Services()
	rules2 := session2.Rules()
	_, _ = nodes2.SaveNode(ctx, NodeInput{
		Tag:          "HK-Target",
		OutboundJSON: `{"type":"socks","server":"198.51.100.2","server_port":1080,"version":"5"}`,
	})
	preview, err := rules2.PreviewPack(ctx, packJSON)
	if err != nil {
		t.Fatalf("PreviewPack: %v", err)
	}
	if preview.PreRuleCount != 1 || preview.HostCount != 1 || preview.GroupCount != 1 {
		t.Fatalf("unexpected pack preview: %+v", preview)
	}
	res, err := rules2.ImportPack(ctx, packJSON, "prepend")
	if err != nil {
		t.Fatalf("ImportPack: %v", err)
	}
	if res.AddedRules != 1 || res.AddedHosts != 1 || res.AddedGroups != 1 {
		t.Fatalf("unexpected pack import result: %+v", res)
	}
	gotCfg, _ := settings2.Get(ctx)
	if len(gotCfg.DNS.Hosts) != 1 || gotCfg.DNS.Hosts[0].Domain != "github.com" {
		t.Fatalf("expected imported DNS hosts, got %+v", gotCfg.DNS.Hosts)
	}
}

func TestTCPLatencyPruneTimedOutAndExitInspect(t *testing.T) {
	ctx := context.Background()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	remote := &fakeExitRemote{
		remoteFixture: &remoteFixture{},
		exitInfo:   telemetry.ExitInfo{IP: "203.0.113.88", Country: "Singapore", CountryCode: "SG", ASN: "AS13335", Org: "Cloudflare", LatencyMs: 45},
	}
	session := NewSession(remote)
	core, nodes, _ := session.Services()
	nOK, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "Local-Alive",
		OutboundJSON: `{"type":"socks","server":"127.0.0.1","server_port":` + strconv.Itoa(port) + `,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode alive: %v", err)
	}
	nDead, err := nodes.SaveNode(ctx, NodeInput{
		Tag:          "Dead-Node",
		OutboundJSON: `{"type":"socks","server":"127.0.0.1","server_port":1,"version":"5"}`,
	})
	if err != nil {
		t.Fatalf("SaveNode dead: %v", err)
	}

	delays, err := core.LatencyTestWithMode(ctx, []string{nOK.ID}, "tcp")
	if err != nil || delays[nOK.ID] <= 0 {
		t.Fatalf("TCP latency test failed: delays=%+v err=%v", delays, err)
	}
	// Mark nDead as timed out and prune it.
	session.markLatency([]string{nDead.ID}, map[string]int{nDead.ID: -1})
	pruned, err := nodes.PruneTimedOut(ctx)
	if err != nil || pruned.Removed != 1 {
		t.Fatalf("PruneTimedOut = %+v, err=%v", pruned, err)
	}
	exitInfo, err := nodes.InspectExit(ctx, nOK.ID)
	if err != nil || exitInfo.IP != "203.0.113.88" || exitInfo.ASN != "AS13335" {
		t.Fatalf("InspectExit = %+v, err=%v", exitInfo, err)
	}
}
