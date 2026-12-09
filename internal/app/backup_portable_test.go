package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/store"
)

func TestPortableBackupFullStateAndRollback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	storage := store.New(filepath.Join(dir, "state.dat"))
	s, err := NewPersistentSession(&remoteFixture{}, storage)
	if err != nil {
		t.Fatal(err)
	}
	s.SetDataDirs(dir, filepath.Join(dir, "logs"), nil)

	_, nodesSvc, settingsSvc := s.Services()
	if _, err := s.Subs().AddFromText(ctx, "portable-sub", "socks5://user1:pass-secret@198.51.100.1:1080#Relay\nsocks5://198.51.100.2:1081#Exit"); err != nil {
		t.Fatal(err)
	}
	list, _ := nodesSvc.List(ctx)
	relayID, exitID := list.Nodes[0].ID, list.Nodes[1].ID
	if err := nodesSvc.SetDetour(ctx, exitID, relayID); err != nil {
		t.Fatal(err)
	}
	cfg, _ := settingsSvc.Get(ctx)
	cfg.ExtraInbounds = []spec.PortBinding{
		{ID: "jp1", Name: "日本出口", Port: 17899, Target: exitID, Enabled: true},
	}
	if err := settingsSvc.Set(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	backupPath := filepath.Join(t.TempDir(), "cross-machine.ferry")
	if err := s.System().ExportPortableBackup(ctx, backupPath, "MyStrongPass#2026"); err != nil {
		t.Fatalf("导出跨机备份失败: %v", err)
	}
	raw, _ := os.ReadFile(backupPath)
	for _, secret := range []string{"pass-secret", "MyStrongPass#2026", "198.51.100.1"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("跨机备份泄漏明文 %q", secret)
		}
	}

	info, err := s.System().InspectBackup(ctx, backupPath)
	if err != nil || info.Format != "portable" {
		t.Fatalf("备份格式识别错误: info=%+v err=%v", info, err)
	}

	// Legacy RestoreBackup gives clear error on portable file
	if err := s.System().RestoreBackup(ctx, backupPath); err == nil || !strings.Contains(err.Error(), "口令") {
		t.Fatalf("旧 RestoreBackup 应提示口令格式，实际: %v", err)
	}

	// Restore into a fresh session with wrong passphrase must fail cleanly
	targetDir := t.TempDir()
	restored, _ := NewPersistentSession(&remoteFixture{}, store.New(filepath.Join(targetDir, "state.dat")))
	restored.SetDataDirs(targetDir, filepath.Join(targetDir, "logs"), nil)
	if err := (&Settings{restored}).SetTheme(ctx, "dark"); err != nil {
		t.Fatal(err)
	}
	if err := restored.System().RestorePortableBackup(ctx, backupPath, "WrongPass#2026"); err == nil || !strings.Contains(err.Error(), "口令错误") {
		t.Fatalf("错口令应返回明确错误，实际: %v", err)
	}

	// Restore with correct passphrase restores detour + extraInbounds + pre-restore snapshot
	if err := restored.System().RestorePortableBackup(ctx, backupPath, "MyStrongPass#2026"); err != nil {
		t.Fatalf("恢复跨机备份失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(targetDir, "state.pre-restore.dat")); err != nil {
		t.Fatalf("未生成恢复前快照: %v", err)
	}
	rNodes, _ := (&Nodes{restored}).List(ctx)
	if len(rNodes.Nodes) != 2 || rNodes.Nodes[1].Detour != relayID {
		t.Fatalf("恢复后 detour 字段丢失: %+v", rNodes.Nodes)
	}
	rCfg, _ := (&Settings{restored}).Get(ctx)
	if len(rCfg.ExtraInbounds) != 1 || rCfg.ExtraInbounds[0].Port != 17899 {
		t.Fatalf("恢复后 ExtraInbounds 丢失: %+v", rCfg.ExtraInbounds)
	}

	// Also verify RestorePortableBackup auto-handles legacy DPAPI backups
	dpapiPath := filepath.Join(t.TempDir(), "legacy.ferry")
	if err := s.System().ExportBackup(ctx, dpapiPath); err != nil {
		t.Fatal(err)
	}
	dpapiInfo, err := s.System().InspectBackup(ctx, dpapiPath)
	if err != nil || dpapiInfo.Format != "dpapi" {
		t.Fatalf("DPAPI 格式识别失败: %+v %v", dpapiInfo, err)
	}
	restoredDPAPI, _ := emptySession()
	if err := restoredDPAPI.System().RestorePortableBackup(ctx, dpapiPath, ""); err != nil {
		t.Fatalf("统一恢复接口兼容 DPAPI 失败: %v", err)
	}
}
