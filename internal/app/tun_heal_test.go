package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ferry/internal/netmon"
	"ferry/internal/spec"
)

type failingStartRemote struct {
	remoteFixture
	failStart bool
}

func (f *failingStartRemote) Start(ctx context.Context, data json.RawMessage) error {
	if f.failStart {
		return errors.New("tun start failed")
	}
	return f.remoteFixture.Start(ctx, data)
}

func TestTunSelfHealDebounceCooldownAndBackoff(t *testing.T) {
	ctx := context.Background()
	remote := &failingStartRemote{}
	session := NewSession(remote)
	session.SetServiceController(&fakeServiceController{installed: true, running: true})
	if _, err := session.Subs().AddFromText(ctx, "s", "socks5://198.51.100.1:1080#N1"); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	session.config.Inbound.Tun.Enabled = true
	session.mu.Unlock()
	if err := (&Core{session}).Start(ctx); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	healer := session.ensureTunHealer()
	healer.now = func() time.Time { return now }
	healer.cooldown = 15 * time.Second

	// 1st heal succeeds and logs reason + duration
	startsBefore := remote.starts
	if err := session.HealTunOnNetworkEvent(ctx, "power_resume"); err != nil {
		t.Fatalf("首次 TUN 自愈失败: %v", err)
	}
	if remote.starts != startsBefore+1 {
		t.Fatalf("期望内核重启 1 次，实际 starts=%d", remote.starts)
	}
	session.inspection.mu.Lock()
	lastLog := session.inspection.logs[len(session.inspection.logs)-1].Message
	session.inspection.mu.Unlock()
	if !strings.Contains(lastLog, "power_resume") || !strings.Contains(lastLog, "恢复成功") {
		t.Fatalf("自愈日志缺少触发原因或耗时: %q", lastLog)
	}

	// Within cooldown (5s later): skipped!
	now = now.Add(5 * time.Second)
	if err := session.HealTunOnNetworkEvent(ctx, "route_change"); err != nil {
		t.Fatal(err)
	}
	if remote.starts != startsBefore+1 {
		t.Fatal("冷却期内不应重复重启 TUN")
	}

	// Simulate 3 consecutive failures -> pauses auto-heal for 5 min
	remote.failStart = true
	for i := 0; i < 3; i++ {
		now = now.Add(20 * time.Second)
		if err := session.HealTunOnNetworkEvent(ctx, "route_change"); err == nil {
			t.Fatalf("第 %d 次模拟失败应返回错误", i+1)
		}
	}
	// 4th attempt 20s later must be suppressed by backoff pause!
	remote.failStart = false
	now = now.Add(20 * time.Second)
	if err := session.HealTunOnNetworkEvent(ctx, "route_change"); err != nil {
		t.Fatalf("冷却退避期间应静默跳过，实际返回: %v", err)
	}
	if remote.starts != startsBefore+1 {
		t.Fatal("达到失败上限后在 5 分钟退避期内不应再触发重启")
	}
}

func TestNetworkEventsAvoidStartupSelfKillAndDoubleRestart(t *testing.T) {
	ctx := context.Background()
	remote := &failingStartRemote{}
	session := NewSession(remote)
	session.SetServiceController(&fakeServiceController{installed: true, running: true})
	if _, err := session.Subs().AddFromText(ctx, "s", "socks5://198.51.100.1:1080#N1"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := (&Settings{session}).Get(ctx)
	cfg.DNS.Servers = []spec.DNSServer{{ID: "corp-dns", Name: "Corp", Address: "udp://10.20.0.53:53", Detour: "direct"}}
	cfg.DNS.Rules = []spec.DNSRule{{ID: "r-corp", Name: "Corp", Enabled: false, Domains: []string{"corp.internal"}, Server: "corp-dns"}}
	cfg.AutoSceneEnabled = true
	cfg.Scenes = []NetworkScene{
		{ID: "office", Name: "Office", Enabled: true, SSIDs: []string{"CorpWiFi"}, EnableIntranetDNS: boolPtr(true)},
	}
	if err := (&Settings{session}).Set(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	session.config.Inbound.Tun.Enabled = true
	session.mu.Unlock()
	if err := (&Core{session}).Start(ctx); err != nil {
		t.Fatal(err)
	}

	fpHome := netmon.NetworkFingerprint{SSID: "HomeWiFi", Subnets: []string{"192.168.1.0/24"}, Gateways: []string{"192.168.1.1"}, Hash: "hash-home"}
	fpOffice := netmon.NetworkFingerprint{SSID: "CorpWiFi", Subnets: []string{"10.20.0.0/16"}, Gateways: []string{"10.20.0.1"}, Hash: "hash-office"}
	var curFP atomic.Value
	curFP.Store(fpHome)
	var tunHealthy atomic.Bool
	tunHealthy.Store(true)

	healer := session.ensureTunHealer()
	healer.cooldown = 1 * time.Millisecond
	healer.tunHealthy = func() bool { return tunHealthy.Load() }

	session.mu.Lock()
	rt := session.ensureSceneRuntimeLocked()
	rt.lastFingerprint = fpHome
	rt.lastAppliedHash = fpHome.Hash
	rt.fingerprintFn = func() netmon.NetworkFingerprint { return curFP.Load().(netmon.NetworkFingerprint) }
	session.mu.Unlock()

	events := make(chan netmon.Event, 16)
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		session.consumeNetworkEvents(runCtx, events, 20*time.Millisecond, 30*time.Millisecond)
	}()
	defer func() {
		cancel()
		<-done
	}()

	// 1. Unrelated route/interface churn with unchanged fingerprint and healthy TUN must NOT restart core.
	startsBefore := remote.starts
	events <- netmon.Event{Reason: netmon.ReasonRouteChange}
	events <- netmon.Event{Reason: netmon.ReasonInterfaceChange}
	time.Sleep(80 * time.Millisecond)
	if remote.starts != startsBefore {
		t.Fatalf("expected 0 restarts on unchanged network with healthy TUN, got %d", remote.starts-startsBefore)
	}

	waitStarts := func(want int) {
		t.Helper()
		deadline := time.Now().Add(1500 * time.Millisecond)
		for time.Now().Before(deadline) {
			if remote.starts >= want {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		// Extra settle window to ensure no second spurious restart fires.
		time.Sleep(60 * time.Millisecond)
		if remote.starts != want {
			t.Fatalf("expected %d total restarts (delta %d), got %d (delta %d)", want, want-startsBefore, remote.starts, remote.starts-startsBefore)
		}
	}

	// 2. Switching to Office triggers scene reconfigure -> must restart ONCE (no double restart!).
	curFP.Store(fpOffice)
	events <- netmon.Event{Reason: netmon.ReasonInterfaceChange}
	waitStarts(startsBefore + 1)

	// 3. Sleep/wake power resume with unchanged fingerprint MUST heal TUN once.
	events <- netmon.Event{Reason: netmon.ReasonPowerResume}
	waitStarts(startsBefore + 2)

	// 4. Disappeared TUN adapter on route event MUST heal TUN once.
	tunHealthy.Store(false)
	events <- netmon.Event{Reason: netmon.ReasonRouteChange}
	waitStarts(startsBefore + 3)
}
