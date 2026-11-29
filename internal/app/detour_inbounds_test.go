package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ferry/internal/spec"
)

func TestNodeDetourAndExtraInboundsLifecycle(t *testing.T) {
	ctx := context.Background()
	session := NewSession(&remoteFixture{})
	_, nodesSvc, settingsSvc := session.Services()
	subsSvc := session.Subs()

	// Import 2 nodes
	_, err := subsSvc.AddFromText(ctx, "chain-test", "socks5://198.51.100.1:1080#Relay\nsocks5://198.51.100.2:1081#Exit")
	if err != nil {
		t.Fatalf("导入节点失败: %v", err)
	}
	list, err := nodesSvc.List(ctx)
	if err != nil || len(list.Nodes) != 2 {
		t.Fatalf("读取节点失败: %v", err)
	}
	relayID, exitID := list.Nodes[0].ID, list.Nodes[1].ID

	// Set detour: Exit -> Relay
	if err := nodesSvc.SetDetour(ctx, exitID, relayID); err != nil {
		t.Fatalf("设置前置代理失败: %v", err)
	}
	list, _ = nodesSvc.List(ctx)
	if list.Nodes[1].Detour != relayID || list.Nodes[1].DetourName != "Relay" {
		t.Fatalf("节点列表未返回前置代理信息: %+v", list.Nodes[1])
	}

	// Setting Relay -> Exit must be rejected as cycle
	if err := nodesSvc.SetDetour(ctx, relayID, exitID); err == nil {
		t.Fatal("成环的前置代理应被拒绝")
	}

	// Single node export should include detour dependency in singbox format and succeed in uri format
	exportedJSON, err := subsSvc.ExportNode(ctx, exitID, "singbox")
	if err != nil || !strings.Contains(exportedJSON, `"detour": "Relay"`) {
		t.Fatalf("单节点 sing-box 导出失败: %v\n%s", err, exportedJSON)
	}
	if _, err := subsSvc.ExportNode(ctx, exitID, "uri"); err != nil {
		t.Fatalf("单节点 URI 导出失败: %v", err)
	}

	// Configure ExtraInbounds through Settings
	cfg, err := settingsSvc.Get(ctx)
	if err != nil {
		t.Fatalf("读取设置失败: %v", err)
	}
	cfg.ExtraInbounds = []spec.PortBinding{
		{ID: "jp-fixed", Name: "日本固定出口", Port: 17891, AllowLAN: false, Target: exitID, Enabled: true},
	}
	if err := settingsSvc.Set(ctx, cfg); err != nil {
		t.Fatalf("保存额外入站失败: %v", err)
	}
	got, _ := settingsSvc.Get(ctx)
	if len(got.ExtraInbounds) != 1 || got.ExtraInbounds[0].Port != 17891 {
		t.Fatalf("额外入站未正确保存: %+v", got.ExtraInbounds)
	}

	// Verify snapshot JSON round-trip preserves both detour and extraInbounds
	session.mu.Lock()
	snap := session.snapshot()
	session.mu.Unlock()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("快照序列化失败: %v", err)
	}
	decoded, err := decodeSession(raw)
	if err != nil {
		t.Fatalf("快照反序列化失败: %v", err)
	}
	if len(decoded.Config.Inbound.ExtraInbounds) != 1 || decoded.Config.Nodes[1].Detour != relayID {
		t.Fatalf("解码后字段丢失: %+v", decoded.Config)
	}

	// Clear detour
	if err := nodesSvc.SetDetour(ctx, exitID, ""); err != nil {
		t.Fatalf("清除前置代理失败: %v", err)
	}
}
