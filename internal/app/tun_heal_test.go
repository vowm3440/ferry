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

type blockingStopRemote struct {
	remoteFixture
	entered chan struct{}
	release chan struct{}
}

type wakeProxyFixture struct {
	enabled  bool
	port     int
	enables  int
	disables int
}

func (p *wakeProxyFixture) Status() (bool, string, error) { return p.enabled, "127.0.0.1:7890", nil }
func (p *wakeProxyFixture) Enable(port int) error {
	p.enabled, p.port = true, port
	p.enables++
	return nil
}
func (p *wakeProxyFixture) Disable() error {
	p.enabled = false
	p.disables++
	return nil
}

func (r *blockingStopRemote) Stop(ctx context.Context) error {
	close(r.entered)
	select {
	case <-r.release:
		return r.remoteFixture.Stop(ctx)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestTunHealingReleasesSessionLockDuringRemoteStop(t *testing.T) {
	s, fixture := configured(t)
	remote := &blockingStopRemote{remoteFixture: *fixture, entered: make(chan struct{}), release: make(chan struct{})}
	remote.state.Status = "running"
	s.remote = remote
	s.config.Inbound.Tun.Enabled = true
	s.recovery.desired = true
	s.SetServiceController(&fakeServiceController{installed: true, running: true})
	s.ensureTunHealer().cooldown = 0
	healDone := make(chan error, 1)
	go func() { healDone <- s.HealTunOnNetworkEvent(context.Background(), netmon.ReasonPowerResume) }()
	<-remote.entered
	statusDone := make(chan error, 1)
	go func() {
		_, err := s.Scenes().Status(context.Background())
		statusDone <- err
	}()
	select {
	case err := <-statusDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(100 * time.Millisecond):
		close(remote.release)
		<-healDone
		t.Fatal("session lock remained held during remote TUN stop")
	}
	close(remote.release)
	if err := <-healDone; err != nil {
		t.Fatal(err)
	}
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

func TestPowerResumeRefreshesOwnedSystemProxy(t *testing.T) {
	s, _ := configured(t)
	if err := (&Core{s}).Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	proxy := &wakeProxyFixture{}
	s.SetProxyController(proxy)
	s.mu.Lock()
	s.recovery.proxyWanted = true
	fp := netmon.NetworkFingerprint{SSID: "home", Hash: "home-hash"}
	rt := s.ensureSceneRuntimeLocked()
	rt.lastFingerprint = fp
	rt.fingerprintFn = func() netmon.NetworkFingerprint { return fp }
	s.mu.Unlock()

	s.handleNetworkEventBatch(t.Context(), netmon.ReasonPowerResume, fp.Hash)
	if !proxy.enabled || proxy.enables != 1 || proxy.port != 7890 {
		t.Fatalf("wake did not refresh owned system proxy: enabled=%t calls=%d port=%d", proxy.enabled, proxy.enables, proxy.port)
	}
}

func TestPendingTunWakeWaitsForCooldownAndCompleteFingerprint(t *testing.T) {
	newSession := func(t *testing.T) (*Session, *failingStartRemote, *tunHealer, *netmon.NetworkFingerprint) {
		t.Helper()
		s, fixture := configured(t)
		remote := &failingStartRemote{remoteFixture: *fixture}
		s.remote = remote
		s.mu.Lock()
		s.config.Inbound.Tun.Enabled = true
		s.recovery.desired = true
		s.mu.Unlock()
		s.SetServiceController(&fakeServiceController{installed: true, running: true})
		h := s.ensureTunHealer()
		h.tunHealthy = func() bool { return true }
		fp := &netmon.NetworkFingerprint{SSID: "home", Hash: "home-hash"}
		s.mu.Lock()
		rt := s.ensureSceneRuntimeLocked()
		rt.lastFingerprint = *fp
		rt.fingerprintFn = func() netmon.NetworkFingerprint { return *fp }
		s.mu.Unlock()
		return s, remote, h, fp
	}

	t.Run("cooldown", func(t *testing.T) {
		s, remote, h, _ := newSession(t)
		h.cooldown = 80 * time.Millisecond
		if err := s.HealTunOnNetworkEvent(t.Context(), netmon.ReasonRouteChange); err != nil {
			t.Fatal(err)
		}
		starts := remote.starts
		ctx, cancel := context.WithCancel(t.Context())
		events := make(chan netmon.Event, 1)
		done := make(chan struct{})
		go func() {
			s.consumeNetworkEvents(ctx, events, 5*time.Millisecond, 5*time.Millisecond)
			close(done)
		}()
		events <- netmon.Event{Reason: netmon.ReasonPowerResume}
		want := starts + 1
		deadline := time.Now().Add(time.Second)
		for remote.starts < want && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		<-done
		if remote.starts != want {
			t.Fatalf("pending wake did not heal when cooldown expired: starts=%d want=%d", remote.starts, want)
		}
	})

	t.Run("incomplete-fingerprint", func(t *testing.T) {
		s, remote, h, fp := newSession(t)
		h.cooldown = 0
		starts := remote.starts
		*fp = netmon.NetworkFingerprint{}
		s.handleNetworkEventBatch(t.Context(), netmon.ReasonPowerResume, "home-hash")
		if remote.starts != starts {
			t.Fatalf("incomplete fingerprint restarted immediately: starts=%d want=%d", remote.starts, starts)
		}
		if got := s.sceneRT.lastFingerprint.Hash; got != "home-hash" {
			t.Fatalf("incomplete fingerprint replaced the last stable value: %q", got)
		}
		*fp = netmon.NetworkFingerprint{SSID: "office", Hash: "office-hash"}
		s.handleNetworkEventBatch(t.Context(), netmon.ReasonInterfaceChange, "home-hash")
		if remote.starts != starts+1 {
			t.Fatalf("pending wake did not heal after fingerprint recovered: starts=%d want=%d", remote.starts, starts+1)
		}
	})
}

func TestFailedTunWakeDisablesOwnedSystemProxy(t *testing.T) {
	s, fixture := configured(t)
	remote := &failingStartRemote{remoteFixture: *fixture, failStart: true}
	remote.state.Status = "running"
	s.remote = remote
	s.mu.Lock()
	s.config.Inbound.Tun.Enabled = true
	s.recovery.desired = true
	s.recovery.proxyWanted = true
	s.mu.Unlock()
	s.SetServiceController(&fakeServiceController{installed: true, running: true})
	proxy := &wakeProxyFixture{enabled: true, port: 7890}
	s.SetProxyController(proxy)
	s.ensureTunHealer().cooldown = 0

	if err := s.HealTunOnNetworkEvent(t.Context(), netmon.ReasonPowerResume); err == nil {
		t.Fatal("failed TUN restart was hidden")
	}
	if proxy.enabled || proxy.disables != 1 || s.recovery.proxyWanted {
		t.Fatalf("failed TUN restart left owned proxy active: enabled=%t disables=%d wanted=%t", proxy.enabled, proxy.disables, s.recovery.proxyWanted)
	}
}
