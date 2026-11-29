package app

import (
	"context"
	"path/filepath"
	"testing"

	"ferry/internal/store"
)

type trackingRemote struct {
	remoteFixture
	selectedCalls [][2]string
}

func (r *trackingRemote) SelectNode(_ context.Context, group, node string) error {
	r.selectedCalls = append(r.selectedCalls, [2]string{group, node})
	return nil
}

func TestImportedNodeTrafficDetection(t *testing.T) {
	ctx := context.Background()
	session := NewSession(&remoteFixture{})
	subs := session.Subs()

	// Case 1: Node tags with used/total + expiry date
	text := "socks5://198.51.100.1:1080#%E5%B7%B2%E7%94%A8%E6%B5%81%E9%87%8F%EF%BC%9A25GB%20%2F%20100GB\n" +
		"socks5://198.51.100.2:1081#%E5%A5%97%E9%A4%90%E5%88%B0%E6%9C%9F%EF%BC%9A2026-12-31\n" +
		"socks5://198.51.100.3:1082#HK-01"
	sub, err := subs.AddFromText(ctx, "airport-a", text)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	wantUsed := int64(25) << 30
	wantTotal := int64(100) << 30
	if sub.UsedBytes != wantUsed || sub.TotalBytes != wantTotal || sub.ExpiresAt == 0 {
		t.Fatalf("未正确检测已用/总流量和到期时间: used=%d total=%d exp=%d", sub.UsedBytes, sub.TotalBytes, sub.ExpiresAt)
	}

	// Case 2: Separate used + remaining nodes -> derives total = used + remaining
	text2 := "socks5://198.51.100.4:1080#%E5%B7%B2%E7%94%A8%EF%BC%9A10GB\n" +
		"socks5://198.51.100.5:1081#%E5%89%A9%E4%BD%99%E6%B5%81%E9%87%8F%EF%BC%9A40GB"
	sub2, err := subs.AddFromText(ctx, "airport-b", text2)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if sub2.UsedBytes != (10<<30) || sub2.TotalBytes != (50<<30) {
		t.Fatalf("已用+剩余推导总流量失败: used=%d total=%d remain=%d", sub2.UsedBytes, sub2.TotalBytes, sub2.RemainingBytes)
	}

	// Case 3: Remaining-only node -> populates RemainingBytes
	text3 := "socks5://198.51.100.6:1080#%E5%89%A9%E4%BD%99%E6%B5%81%E9%87%8F%EF%BC%9A88.5GB"
	sub3, err := subs.AddFromText(ctx, "airport-c", text3)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if sub3.RemainingBytes <= 0 {
		t.Fatalf("仅剩余流量节点未检测出 RemainingBytes: %+v", sub3)
	}

	// Case 4: Comment header subscription-userinfo in pasted text
	text4 := "# subscription-userinfo: upload=1073741824; download=2147483648; total=10737418240; expire=1798761600\n" +
		"socks5://198.51.100.7:1080#JP-01"
	sub4, err := subs.AddFromText(ctx, "airport-d", text4)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if sub4.UsedBytes != (3<<30) || sub4.TotalBytes != (10<<30) || sub4.ExpiresAt != 1798761600000 {
		t.Fatalf("注释 subscription-userinfo 解析失败: %+v", sub4)
	}
}

func TestOfflineNodeSwitchPersistsAndAppliesOnStart(t *testing.T) {
	ctx := context.Background()
	storage := store.New(filepath.Join(t.TempDir(), "state.dat"))
	remote := &trackingRemote{}
	session, err := NewPersistentSession(remote, storage)
	if err != nil {
		t.Fatal(err)
	}
	coreSvc, nodesSvc, _ := session.Services()
	if _, err := session.Subs().AddFromText(ctx, "s", "socks5://198.51.100.1:1080#NodeA\nsocks5://198.51.100.2:1081#NodeB"); err != nil {
		t.Fatal(err)
	}
	list, _ := nodesSvc.List(ctx)
	nodeB := list.Nodes[1].ID

	// Core is stopped: selecting NodeB must succeed without calling remote
	if err := coreSvc.SelectNode(ctx, "proxy", nodeB); err != nil {
		t.Fatalf("离线切换节点失败: %v", err)
	}
	if len(remote.selectedCalls) != 0 {
		t.Fatalf("未启动内核时不应调用 remote.SelectNode: %+v", remote.selectedCalls)
	}
	list, _ = nodesSvc.List(ctx)
	if list.Groups[0].Selected != nodeB || !list.Nodes[1].Selected {
		t.Fatalf("离线切换未反映在节点列表: group=%+v nodes=%+v", list.Groups[0], list.Nodes)
	}

	// Reload from disk -> selection must persist across restarts
	reloadedRemote := &trackingRemote{}
	reloaded, err := NewPersistentSession(reloadedRemote, storage)
	if err != nil {
		t.Fatal(err)
	}
	reloadedCore, reloadedNodes, _ := reloaded.Services()
	rList, _ := reloadedNodes.List(ctx)
	if rList.Groups[0].Selected != nodeB {
		t.Fatalf("重启后离线切换记录丢失: got %q want %q", rList.Groups[0].Selected, nodeB)
	}

	// Starting core applies saved selection automatically!
	if err := reloadedCore.Start(ctx); err != nil {
		t.Fatalf("启动内核失败: %v", err)
	}
	if len(reloadedRemote.selectedCalls) != 1 || reloadedRemote.selectedCalls[0] != [2]string{"proxy", nodeB} {
		t.Fatalf("启动内核后未自动应用离线切换节点: %+v", reloadedRemote.selectedCalls)
	}
}
