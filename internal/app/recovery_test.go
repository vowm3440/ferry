package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type crashedRemote struct {
	remoteFixture
	exited, fail bool
	stopErr      error
	stopCalls    int
}

func (r *crashedRemote) Exited() bool { return r.exited }
func (r *crashedRemote) Start(ctx context.Context, data json.RawMessage) error {
	if r.fail {
		return errors.New("synthetic start failure")
	}
	r.exited = false
	return r.remoteFixture.Start(ctx, data)
}
func (r *crashedRemote) Stop(ctx context.Context) error {
	r.stopCalls++
	if r.stopErr != nil {
		return r.stopErr
	}
	return r.remoteFixture.Stop(ctx)
}

type failedSelectionCrashRemote struct{ crashedRemote }

func (r *failedSelectionCrashRemote) SelectNode(context.Context, string, string) error {
	return errors.New("selection restore failed")
}

func TestCoreCrashRecoversAndIntentionalStopDoesNotRestart(t *testing.T) {
	s, fixture := configured(t)
	remote := &crashedRemote{remoteFixture: *fixture}
	s.remote = remote
	ctx := context.Background()
	core := &Core{s}
	if err := core.Start(ctx); err != nil {
		t.Fatal(err)
	}
	proxy := &recoveryProxy{}
	s.SetProxyController(proxy)
	if err := s.System().SetSysProxy(ctx, true); err != nil {
		t.Fatal(err)
	}
	remote.exited = true
	remote.state.Status = "error"
	if err := s.RecoverCore(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if remote.starts != 2 || remote.exited || !proxy.enabled {
		t.Fatal("core crash not recovered")
	}
	if err := core.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	remote.exited = true
	if err := s.RecoverCore(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	if remote.starts != 2 {
		t.Fatal("intentional stop restarted core")
	}
}

func TestCrashRetryBudgetRestoresProxyAndStopsRetrying(t *testing.T) {
	s, fixture := configured(t)
	remote := &crashedRemote{remoteFixture: *fixture}
	s.remote = remote
	ctx := context.Background()
	if err := (&Core{s}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	proxy := &recoveryProxy{enabled: true}
	s.SetProxyController(proxy)
	remote.fail = true
	remote.exited = true
	for range 3 {
		if err := s.RecoverCore(ctx, time.Now()); err == nil {
			t.Fatal("failed recovery hidden")
		}
	}
	if proxy.enabled {
		t.Fatal("dead proxy left enabled")
	}
	remote.fail = false
	if err := s.RecoverCore(ctx, time.Now()); err == nil {
		t.Fatal("retry budget not reported")
	}
	if remote.starts != 1 {
		t.Fatal("retried beyond limit")
	}
}

func TestRecoverCoreStopsCoreWhenSelectionRestoreFails(t *testing.T) {
	s, fixture := configured(t)
	remote := &failedSelectionCrashRemote{crashedRemote: crashedRemote{remoteFixture: *fixture, exited: true}}
	s.remote = remote
	s.selected = map[string]string{"proxy": "test"}
	s.recovery = recoveryState{desired: true, proxyWanted: true}
	proxy := &recoveryProxy{enabled: true}
	s.SetProxyController(proxy)
	err := s.RecoverCore(t.Context(), time.Now())
	if err == nil || remote.starts != 1 || remote.stopCalls != 1 || remote.state.Status != "stopped" || proxy.enabled {
		t.Fatalf("partial recovery was not stopped: err=%v starts=%d stops=%d state=%s proxy=%t", err, remote.starts, remote.stopCalls, remote.state.Status, proxy.enabled)
	}
}

func TestCoreStopDisablesProxyButRetainsDesiredStateWhenStopUnconfirmed(t *testing.T) {
	s, fixture := configured(t)
	remote := &crashedRemote{remoteFixture: *fixture, stopErr: errors.New("remote stop failed")}
	remote.state.Status = "running"
	s.remote = remote
	s.recovery = recoveryState{desired: true, proxyWanted: true}
	proxy := &recoveryProxy{enabled: true}
	s.SetProxyController(proxy)
	err := (&Core{s}).Stop(t.Context())
	if err == nil || proxy.enabled || !s.recovery.desired || s.recovery.proxyWanted {
		t.Fatalf("stop state err=%v proxy=%t desired=%t proxyWanted=%t", err, proxy.enabled, s.recovery.desired, s.recovery.proxyWanted)
	}
}

func TestCoreRestartFailureDisablesProxy(t *testing.T) {
	s, fixture := configured(t)
	remote := &crashedRemote{remoteFixture: *fixture, fail: true}
	s.remote = remote
	s.recovery = recoveryState{desired: true, proxyWanted: true}
	proxy := &recoveryProxy{enabled: true}
	s.SetProxyController(proxy)
	if err := (&Core{s}).Restart(t.Context()); err == nil {
		t.Fatal("restart hid failed core start")
	}
	if proxy.enabled || s.recovery.proxyWanted {
		t.Fatalf("failed restart left proxy on: enabled=%t wanted=%t", proxy.enabled, s.recovery.proxyWanted)
	}
}
