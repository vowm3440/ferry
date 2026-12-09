package app

import (
	"context"
	"testing"
	"time"

	"ferry/internal/netmon"
	"ferry/internal/spec"
)

func boolPtr(v bool) *bool { return &v }

func TestNetworkSceneMatchingPriorityAndWildcard(t *testing.T) {
	scenes := []NetworkScene{
		{
			ID: "office", Name: "公司内网", Enabled: true,
			SSIDs: []string{"Corp-*"}, Subnets: []string{"10.20.0.0/16"},
			ProxyMode: "direct", EnableIntranetDNS: boolPtr(true),
		},
		{
			ID: "wired-lab", Name: "有线实验室", Enabled: true,
			Subnets: []string{"192.168.88.0/24"}, Gateways: []string{"192.168.88.1"},
			ProxyMode: "system",
		},
		{
			ID: "fallback", Name: "默认外出", Enabled: true, IsDefault: true,
			ProxyMode: "tun", EnableIntranetDNS: boolPtr(false),
		},
	}

	// Match SSID wildcard + subnet
	fpOffice := netmon.NetworkFingerprint{
		SSID: "Corp-5G", Subnets: []string{"10.20.5.0/24"}, Gateways: []string{"10.20.0.1"},
		Hash: netmon.ComputeFingerprintHash("Corp-5G", []string{"10.20.5.0/24"}, []string{"10.20.0.1"}),
	}
	if got := MatchNetworkScene(scenes, fpOffice); got == nil || got.ID != "office" {
		t.Fatalf("期望命中 office，实际 %+v", got)
	}

	// Wired (empty SSID) matching subnet + gateway
	fpLab := netmon.NetworkFingerprint{
		SSID: "", Subnets: []string{"192.168.88.0/24"}, Gateways: []string{"192.168.88.1"},
		Hash: netmon.ComputeFingerprintHash("", []string{"192.168.88.0/24"}, []string{"192.168.88.1"}),
	}
	if got := MatchNetworkScene(scenes, fpLab); got == nil || got.ID != "wired-lab" {
		t.Fatalf("期望命中 wired-lab，实际 %+v", got)
	}

	// Unknown Wi-Fi falls back to default scene
	fpCafe := netmon.NetworkFingerprint{
		SSID: "CoffeeShop", Subnets: []string{"172.20.10.0/28"}, Gateways: []string{"172.20.10.1"},
		Hash: netmon.ComputeFingerprintHash("CoffeeShop", []string{"172.20.10.0/28"}, []string{"172.20.10.1"}),
	}
	if got := MatchNetworkScene(scenes, fpCafe); got == nil || got.ID != "fallback" {
		t.Fatalf("期望命中默认场景 fallback，实际 %+v", got)
	}
}

func TestSceneEvaluationManualOverrideAndDebounce(t *testing.T) {
	ctx := context.Background()
	remote := &remoteFixture{}
	session := NewSession(remote)
	session.SetProxyController(&fakeProxyForService{})
	session.ensureTunHealer().tunHealthy = func() bool { return true }
	coreSvc, nodesSvc, settingsSvc := session.Services()
	if _, err := session.Subs().AddFromText(ctx, "s", "socks5://198.51.100.1:1080#NodeA\nsocks5://198.51.100.2:1081#NodeB"); err != nil {
		t.Fatal(err)
	}
	list, _ := nodesSvc.List(ctx)
	nodeB := list.Nodes[1].ID

	cfg, _ := settingsSvc.Get(ctx)
	cfg.DNS.Servers = []spec.DNSServer{{ID: "corp-dns", Name: "Corp", Address: "udp://10.20.0.53:53", Detour: "direct"}}
	cfg.DNS.Rules = []spec.DNSRule{{ID: "r-corp", Name: "CorpDomain", Enabled: false, Domains: []string{"corp.internal"}, Server: "corp-dns"}}
	cfg.AutoSceneEnabled = true
	cfg.Scenes = []NetworkScene{
		{ID: "office", Name: "公司", Enabled: true, SSIDs: []string{"CorpWiFi"}, ProxyMode: "direct", EnableIntranetDNS: boolPtr(true)},
		{ID: "home", Name: "家里", Enabled: true, SSIDs: []string{"HomeWiFi"}, ProxyMode: "system", PrimaryOutbound: nodeB, EnableIntranetDNS: boolPtr(false)},
	}
	if err := settingsSvc.Set(ctx, cfg); err != nil {
		t.Fatalf("保存场景设置失败: %v", err)
	}
	if err := coreSvc.Start(ctx); err != nil {
		t.Fatal(err)
	}

	fpOffice := netmon.NetworkFingerprint{SSID: "CorpWiFi", Subnets: []string{"10.20.0.0/16"}, Gateways: []string{"10.20.0.1"}, Hash: "hash-office"}
	status, err := session.EvaluateScene(ctx, fpOffice, false)
	if err != nil {
		t.Fatalf("评估场景失败: %v", err)
	}
	if status.ActiveSceneID != "office" || session.config.Mode != "direct" || !session.config.DNS.Rules[0].Enabled {
		t.Fatalf("场景动作未生效: status=%+v mode=%s dnsRule=%v", status, session.config.Mode, session.config.DNS.Rules[0].Enabled)
	}

	// User manually changes mode -> manual override protects current fingerprint
	if err := coreSvc.SetMode(ctx, "rule"); err != nil {
		t.Fatal(err)
	}
	status, _ = session.Scenes().Status(ctx)
	if !status.ManualOverride {
		t.Fatal("手动修改模式后应标记 ManualOverride")
	}
	// Re-evaluating same network must NOT revert user's mode back to direct
	_, _ = session.EvaluateScene(ctx, fpOffice, false)
	if session.config.Mode != "rule" {
		t.Fatalf("手动覆盖保护失效，模式被强制切回: %s", session.config.Mode)
	}

	// Switching to a different network clears manual override and applies new scene
	fpHome := netmon.NetworkFingerprint{SSID: "HomeWiFi", Subnets: []string{"192.168.1.0/24"}, Gateways: []string{"192.168.1.1"}, Hash: "hash-home"}
	status, err = session.EvaluateScene(ctx, fpHome, false)
	if err != nil {
		t.Fatalf("切换网络评估失败: %v", err)
	}
	if status.ActiveSceneID != "home" || status.ManualOverride || session.config.DNS.Rules[0].Enabled {
		t.Fatalf("新网络场景未生效或未清除手动覆盖: status=%+v dnsEnabled=%v", status, session.config.DNS.Rules[0].Enabled)
	}

	// Pause / resume auto-switching
	pausedStatus, _ := session.Scenes().SetPaused(ctx, true)
	if !pausedStatus.Paused {
		t.Fatal("暂停场景切换失败")
	}
	_, _ = session.EvaluateScene(ctx, fpOffice, false)
	if session.config.Mode == "direct" {
		t.Fatal("暂停期间不应自动切换场景")
	}

	// Verify debounced event consumer merges rapid burst into single evaluation
	events := make(chan netmon.Event, 8)
	session.mu.Lock()
	session.ensureSceneRuntimeLocked().paused = false
	session.ensureSceneRuntimeLocked().fingerprintFn = func() netmon.NetworkFingerprint { return fpOffice }
	session.mu.Unlock()
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		session.consumeNetworkEvents(runCtx, events, 30*time.Millisecond, 40*time.Millisecond)
	}()
	events <- netmon.Event{Reason: netmon.ReasonInterfaceChange}
	events <- netmon.Event{Reason: netmon.ReasonRouteChange}
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done
	if session.config.Mode != "direct" {
		t.Fatalf("防抖事件流未触发场景切换，当前 mode=%s", session.config.Mode)
	}
}

func TestSceneIntranetDNSTogglePreservesDomesticAndPublicDNSRules(t *testing.T) {
	ctx := context.Background()
	session := NewSession(&remoteFixture{})
	_, _, settingsSvc := session.Services()
	if _, err := session.Subs().AddFromText(ctx, "s", "socks5://198.51.100.1:1080#NodeA"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := settingsSvc.Get(ctx)
	cfg.DNS.Servers = []spec.DNSServer{
		{ID: "corp-ip", Name: "CorpIP", Address: "udp://10.20.0.53:53", Detour: "direct"},
		{ID: "corp-flag", Name: "CorpFlag", Address: "https://203.0.113.53/dns-query", Detour: "direct", IsIntranet: true},
		{ID: "pub-doh", Name: "AliDoH", Address: "https://223.6.6.6/dns-query", Detour: "direct"},
	}
	cfg.DNS.Rules = []spec.DNSRule{
		{ID: "dns-preset-cn", Name: "国内域名直连", Enabled: true, Domains: []string{"geosite:cn"}, Server: "direct"},
		{ID: "dns-preset-intranet", Name: "内网预设", Enabled: true, Domains: []string{"*.corp"}, Server: "direct"},
		{ID: "r-corp-ip", Name: "内网IP上游", Enabled: true, Domains: []string{"*.office.local"}, Server: "corp-ip"},
		{ID: "r-corp-flag", Name: "内网标记上游", Enabled: true, Domains: []string{"*.corp.example"}, Server: "corp-flag"},
		{ID: "r-pub-custom", Name: "公网自定义", Enabled: true, Domains: []string{"example.org"}, Server: "pub-doh"},
		{ID: "r-remote", Name: "海外强制", Enabled: true, Domains: []string{"openai.com"}, Server: "remote"},
	}
	cfg.AutoSceneEnabled = true
	cfg.Scenes = []NetworkScene{
		{ID: "home", Name: "家里", Enabled: true, SSIDs: []string{"HomeWiFi"}, EnableIntranetDNS: boolPtr(false)},
		{ID: "office", Name: "公司", Enabled: true, SSIDs: []string{"CorpWiFi"}, EnableIntranetDNS: boolPtr(true)},
	}
	if err := settingsSvc.Set(ctx, cfg); err != nil {
		t.Fatalf("save settings failed: %v", err)
	}

	fpHome := netmon.NetworkFingerprint{SSID: "HomeWiFi", Hash: "hash-home"}
	if _, err := session.EvaluateScene(ctx, fpHome, true); err != nil {
		t.Fatal(err)
	}
	byID := map[string]bool{}
	for _, r := range session.config.DNS.Rules {
		byID[r.ID] = r.Enabled
	}
	for _, id := range []string{"dns-preset-intranet", "r-corp-ip", "r-corp-flag"} {
		if byID[id] {
			t.Errorf("intranet DNS rule %q should be disabled when EnableIntranetDNS=false", id)
		}
	}
	for _, id := range []string{"dns-preset-cn", "r-pub-custom", "r-remote"} {
		if !byID[id] {
			t.Errorf("non-intranet DNS rule %q must remain enabled when EnableIntranetDNS=false", id)
		}
	}

	// Manually disable r-pub-custom, then switch to Office (EnableIntranetDNS=true):
	// intranet rules re-enable while r-pub-custom stays untouched (false).
	session.mu.Lock()
	for i := range session.config.DNS.Rules {
		if session.config.DNS.Rules[i].ID == "r-pub-custom" {
			session.config.DNS.Rules[i].Enabled = false
		}
	}
	session.mu.Unlock()
	fpOffice := netmon.NetworkFingerprint{SSID: "CorpWiFi", Hash: "hash-office"}
	if _, err := session.EvaluateScene(ctx, fpOffice, true); err != nil {
		t.Fatal(err)
	}
	for _, r := range session.config.DNS.Rules {
		byID[r.ID] = r.Enabled
	}
	for _, id := range []string{"dns-preset-intranet", "r-corp-ip", "r-corp-flag"} {
		if !byID[id] {
			t.Errorf("intranet DNS rule %q should be re-enabled when EnableIntranetDNS=true", id)
		}
	}
	if byID["r-pub-custom"] {
		t.Error("EnableIntranetDNS=true must not re-enable unrelated custom public DNS rule")
	}
}
