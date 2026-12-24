package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"ferry/internal/ipc"
)

type rollbackRemote struct {
	remoteFixture
	selected string
}

func (r *rollbackRemote) SelectNode(_ context.Context, _, node string) error {
	r.selected = node
	return nil
}

type unavailableRemote struct{ remoteFixture }

func (r *unavailableRemote) Status(context.Context) (ipc.State, error) {
	return ipc.State{}, context.DeadlineExceeded
}

type failingReconfigureStartRemote struct {
	remoteFixture
	failStart bool
}

func (r *failingReconfigureStartRemote) Start(ctx context.Context, data json.RawMessage) error {
	if r.failStart {
		return errors.New("candidate and rollback start failed")
	}
	return r.remoteFixture.Start(ctx, data)
}

func (r *failingReconfigureStartRemote) StartInMode(ctx context.Context, data json.RawMessage, service bool) error {
	if err := r.Start(ctx, data); err != nil {
		return err
	}
	r.state.ServiceMode = service
	return nil
}

func TestReconfigureDoesNotCommitWhenStateUnknown(t *testing.T) {
	s, _ := configured(t)
	s.remote = &unavailableRemote{}
	next := s.snapshot()
	next.Settings.Theme = "light"
	if err := s.reconfigure(context.Background(), next); err == nil {
		t.Fatal("unknown running state committed")
	}
	if s.settings.Theme == "light" {
		t.Fatal("configuration changed on communication failure")
	}
}

func TestReconfigureFailureRestoresSelectedNode(t *testing.T) {
	s, fixture := configured(t)
	remote := &rollbackRemote{remoteFixture: *fixture}
	s.remote = remote
	ctx := context.Background()
	if err := (&Core{s}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := (&Core{s}).SelectNode(ctx, "proxy", "test"); err != nil {
		t.Fatal(err)
	}
	s.storage = failingStorage{}
	remote.selected = "reset-on-restart"
	next := s.snapshot()
	next.Config.Log.Level = "warn"
	err := s.reconfigure(ctx, next)
	if err == nil {
		t.Fatal("failed storage accepted")
	}
	if remote.selected != "test" {
		t.Fatal("rollback did not restore selected outbound")
	}
	if errors.Is(err, context.Canceled) {
		t.Fatal("wrong failure")
	}
}

func TestReconfigureMovesOwnedProxyToNewMixedPort(t *testing.T) {
	s, _ := configured(t)
	proxy := &recoveryProxy{enabled: true, port: 7890}
	s.SetProxyController(proxy)
	s.recovery.proxyWanted = true
	if err := s.startConfig(t.Context(), s.config); err != nil {
		t.Fatal(err)
	}
	next := s.snapshot()
	next.Config.Inbound.MixedPort = 7891
	if err := s.reconfigure(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	if !proxy.enabled || proxy.port != 7891 {
		t.Fatalf("owned proxy was not moved: enabled=%t port=%d", proxy.enabled, proxy.port)
	}
}

func TestReconfigureDisablesOwnedProxyWhenRollbackCannotRestartCore(t *testing.T) {
	s, base := configured(t)
	remote := &failingReconfigureStartRemote{remoteFixture: *base, failStart: true}
	s.remote = remote
	proxy := &recoveryProxy{enabled: true, port: 7890}
	s.SetProxyController(proxy)
	s.recovery.proxyWanted = true
	old := liveConfiguration{config: s.config, selected: map[string]string{}}
	err := s.rollbackRunning(old, errors.New("candidate failed"))
	if err == nil || proxy.enabled || s.recovery.proxyWanted {
		t.Fatalf("failed rollback left dead proxy: err=%v enabled=%t wanted=%t", err, proxy.enabled, s.recovery.proxyWanted)
	}
}
