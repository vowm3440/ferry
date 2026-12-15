package app

import (
	"strings"
	"testing"
)

func TestHysteria2PortSummaryAndShare(t *testing.T) {
	ctx := t.Context()
	session := NewSession(&remoteFixture{})
	_, nodes, _ := session.Services()
	subs := session.Subs()
	_, err := subs.AddFromText(ctx, "ports", "hy2://pw@[::1]:20000-30000,443\nhy2://pw@host:8443?mport=30000-31000#relay")
	if err != nil {
		t.Fatal(err)
	}
	list, err := nodes.List(ctx)
	if err != nil || len(list.Nodes) != 2 {
		t.Fatalf("list: %v %+v", err, list)
	}
	exit, relay := list.Nodes[0], list.Nodes[1]
	if exit.Port != 20000 || exit.Name != "[::1]:20000" || relay.Port != 8443 {
		t.Errorf("bad summaries: %+v", list.Nodes)
	}
	detail, err := nodes.Get(ctx, exit.ID)
	if err != nil || detail.Node.Port != 20000 || strings.Contains(detail.OutboundJSON, `"server_port"`) {
		t.Errorf("port should only be inferred for display: %v %+v", err, detail)
	}
	if err := nodes.SetDetour(ctx, exit.ID, relay.ID); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"uri", "base64"} {
		if text, err := subs.ExportNode(ctx, exit.ID, format); err == nil || text != "" {
			t.Errorf("%s silently stripped detour", format)
		}
	}
	if text, err := subs.ExportNode(ctx, exit.ID, "clash"); err != nil || !strings.Contains(text, "dialer-proxy: relay") {
		t.Fatalf("missing detour in Clash: %v", err)
	}
}
