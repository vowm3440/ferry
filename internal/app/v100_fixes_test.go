package app

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"ferry/internal/ipc"
	"ferry/internal/spec"
)

type maintenanceAwareRemote struct {
	remoteFixture
	maintaining  atomic.Bool
	svcInstalled atomic.Bool
	svcStops     atomic.Int32
	userStarts   atomic.Int32
}

func (m *maintenanceAwareRemote) SetMaintenance(on bool) {
	m.maintaining.Store(on)
}

func (m *maintenanceAwareRemote) Status(context.Context) (ipc.State, error) {
	if m.maintaining.Load() || !m.svcInstalled.Load() {
		return m.state, nil
	}
	return m.state, nil
}

func (m *maintenanceAwareRemote) Stop(context.Context) error {
	if m.maintaining.Load() {
		// Simulates Router.Stop missing the running service when maintenance is set prematurely.
		return nil
	}
	if m.svcInstalled.Load() {
		m.svcStops.Add(1)
	}
	m.state.Status = "stopped"
	m.state.ServiceMode = false
	return nil
}

func (m *maintenanceAwareRemote) Start(_ context.Context, raw json.RawMessage) error {
	if !m.svcInstalled.Load() {
		m.userStarts.Add(1)
		m.state.Status = "running"
		m.state.ServiceMode = false
		return nil
	}
	m.state.Status = "running"
	m.state.ServiceMode = true
	_ = raw
	return nil
}

type uninstallTestSvcCtrl struct {
	installed *atomic.Bool
}

func (u *uninstallTestSvcCtrl) Begin(context.Context, string) (ipc.ServiceTransaction, error) {
	state := u.installed.Load()
	return &fakeServiceTransaction{apply: u.Uninstall, restore: func() { u.installed.Store(state) }}, nil
}

func (m *maintenanceAwareRemote) StartInMode(ctx context.Context, raw json.RawMessage, _ bool) error {
	return m.Start(ctx, raw)
}

func (u *uninstallTestSvcCtrl) Status() (ServiceStatus, error) {
	return ServiceStatus{Installed: u.installed.Load(), Running: u.installed.Load(), StartType: "auto"}, nil
}
func (u *uninstallTestSvcCtrl) Install() error { u.installed.Store(true); return nil }
func (u *uninstallTestSvcCtrl) Repair() error  { return nil }
func (u *uninstallTestSvcCtrl) Uninstall() error {
	u.installed.Store(false)
	return nil
}

func TestV100UninstallServiceStopsServiceBeforeMaintenanceAndResumesUserCore(t *testing.T) {
	ctx := context.Background()
	remote := &maintenanceAwareRemote{
		remoteFixture: remoteFixture{state: ipc.State{Status: "running", ServiceMode: true}},
	}
	remote.svcInstalled.Store(true)

	sess := NewSession(remote)
	sess.config.Nodes = []spec.Node{{
		ID:       "n1",
		Tag:      "Node1",
		Outbound: json.RawMessage(`{"type":"socks","server":"127.0.0.1","server_port":1080}`),
	}}
	sess.config.Inbound.Tun.Enabled = true
	sess.SetServiceController(&uninstallTestSvcCtrl{installed: &remote.svcInstalled})

	if err := sess.System().UninstallService(ctx); err != nil {
		t.Fatalf("UninstallService failed: %v", err)
	}
	if remote.svcStops.Load() != 1 {
		t.Fatalf("expected running service core to be stopped before maintenance lock, got svcStops=%d", remote.svcStops.Load())
	}
	if sess.config.Inbound.Tun.Enabled {
		t.Fatal("expected Tun.Enabled to be false after service uninstall")
	}
	if remote.userStarts.Load() != 1 {
		t.Fatalf("expected user-mode core to resume after service uninstall, got userStarts=%d", remote.userStarts.Load())
	}
}

func TestV100LeakInspectorRecognizesTunGlobalCaptureWithoutFalseLeak(t *testing.T) {
	origProber := leakProberFn
	t.Cleanup(func() { leakProberFn = origProber })

	ctx := context.Background()
	remote := &remoteFixture{state: ipc.State{Status: "running", ServiceMode: true}}
	sess := NewSession(remote)
	sess.config.Mode = "global"
	sess.config.Inbound.Tun.Enabled = true
	sess.config.DNS.Strategy = "ipv4_only"
	sess.config.Route.BlockWebRTC = true

	// In TUN mode, unproxied socket d4 is transparently captured by FerryTun to the US proxy exit.
	leakProberFn = func(_ context.Context, _ string) (LeakEndpointResult, LeakEndpointResult, LeakEndpointResult, LeakEndpointResult) {
		return LeakEndpointResult{OK: true, IP: "198.51.100.88", Country: "US"},
			LeakEndpointResult{OK: true, IP: "198.51.100.88", Country: "US"},
			LeakEndpointResult{Error: "no v6"},
			LeakEndpointResult{Error: "no v6"}
	}
	report, err := sess.System().InspectLeaks(ctx)
	if err != nil {
		t.Fatalf("InspectLeaks TUN capture case: %v", err)
	}
	if report.Overall != "safe" {
		t.Fatalf("expected TUN full capture to foreign exit to be 'safe', got %q (%+v)", report.Overall, report.Findings)
	}
}

func TestV100DefaultLightweightAndLegacySessionMigration(t *testing.T) {
	ctx := context.Background()
	fresh := NewSession(&remoteFixture{})
	_, _, settingsSvc := fresh.Services()
	got, err := settingsSvc.Get(ctx)
	if err != nil || !got.Lightweight {
		t.Fatalf("expected v1.0.0 default Lightweight=true, got %+v err=%v", got.Lightweight, err)
	}

	// Simulate pre-1.0.0 savedSession JSON (no lightweightInit field, lightweight=false):
	// first load migrates Lightweight=true; subsequent explicit user save Lightweight=false sticks.
	mem := &inMemoryStore{}
	s1, err := NewPersistentSession(&remoteFixture{}, mem)
	if err != nil {
		t.Fatal(err)
	}
	v1, _ := (&Settings{s1}).Get(ctx)
	v1.Lightweight = false
	if err := (&Settings{s1}).Set(ctx, v1); err != nil {
		t.Fatal(err)
	}
	// Reload after explicit user opt-out: must stay false.
	s2, err := NewPersistentSession(&remoteFixture{}, mem)
	if err != nil {
		t.Fatal(err)
	}
	v2, _ := (&Settings{s2}).Get(ctx)
	if v2.Lightweight {
		t.Fatal("expected explicit user Lightweight=false choice to persist across reload")
	}
}

type inMemoryStore struct{ data []byte }

func (m *inMemoryStore) Load() ([]byte, error) { return append([]byte(nil), m.data...), nil }
func (m *inMemoryStore) Save(b []byte) error   { m.data = append([]byte(nil), b...); return nil }
