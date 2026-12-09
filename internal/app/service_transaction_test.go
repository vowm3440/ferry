package app

import (
	"context"
	"encoding/json"
	"errors"
	"ferry/internal/ipc"
	"ferry/internal/spec"
	"testing"
	"time"
)

func (r *remoteFixture) StartInMode(ctx context.Context, data json.RawMessage, service bool) error {
	cfg, err := spec.Decode(data)
	if err != nil {
		return err
	}
	if err := r.Start(ctx, data); err != nil {
		return err
	}
	r.state.ServiceMode = service
	r.state.Mode, r.state.MixedPort, r.state.TunEnabled = cfg.Mode, cfg.Inbound.MixedPort, &cfg.Inbound.Tun.Enabled
	return nil
}

type controlledService struct {
	fakeServiceController
	begin func(context.Context) (ipc.ServiceTransaction, error)
}

func (s *controlledService) Begin(ctx context.Context, _ string) (ipc.ServiceTransaction, error) {
	return s.begin(ctx)
}

type controlledTransaction struct {
	apply  func(context.Context) error
	finish func(bool) error
}

func (t controlledTransaction) Apply(ctx context.Context) error { return t.apply(ctx) }
func (t controlledTransaction) Finish(commit bool) error        { return t.finish(commit) }

type transactionRemote struct {
	remoteFixture
	liveSelection string
	stops         int
	failFirstStop bool
	failRestore   bool
}

func (r *transactionRemote) CurrentSelections(context.Context) (map[string]string, error) {
	return map[string]string{"proxy": r.liveSelection}, nil
}
func (r *transactionRemote) Stop(ctx context.Context) error {
	r.stops++
	err := r.remoteFixture.Stop(ctx)
	r.liveSelection = ""
	if r.failFirstStop && r.stops == 1 {
		return context.DeadlineExceeded
	}
	return err
}
func (r *transactionRemote) SelectNode(_ context.Context, _ string, node string) error {
	r.liveSelection = node
	return nil
}
func (r *transactionRemote) StartInMode(ctx context.Context, raw json.RawMessage, service bool) error {
	if r.failRestore {
		return errors.New("unreachable old core")
	}
	var cfg spec.RunSpec
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return err
	}
	if err := r.remoteFixture.StartInMode(ctx, raw, service); err != nil {
		return err
	}
	r.state.Mode = cfg.Mode
	r.state.TunEnabled = &cfg.Inbound.Tun.Enabled
	return nil
}

func maintenanceFixture(t *testing.T) (*Session, *transactionRemote, *fakeProxyForService) {
	t.Helper()
	s, base := configured(t)
	tun := true
	r := &transactionRemote{remoteFixture: *base, liveSelection: "test"}
	r.state = ipc.State{Status: "running", Mode: "global", ServiceMode: true, TunEnabled: &tun, MixedPort: 9901, CoreInstanceID: "original"}
	s.remote = r
	s.recovery = recoveryState{desired: true, proxyWanted: true, attempts: []time.Time{time.Unix(100, 0)}}
	p := &fakeProxyForService{enabled: true}
	s.SetProxyController(p)
	return s, r, p
}

func TestLateServiceCancelWaitsForSettledHelperBeforeRuntimeRestore(t *testing.T) {
	s, r, p := maintenanceFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	tx := controlledTransaction{apply: func(context.Context) error { cancel(); return ctx.Err() }, finish: func(commit bool) error {
		if commit {
			return errors.New("committed cancelled operation")
		}
		close(entered)
		<-release
		return nil
	}}
	s.SetServiceController(&controlledService{begin: func(context.Context) (ipc.ServiceTransaction, error) { return tx, nil }})
	result := make(chan error, 1)
	go func() { result <- s.System().RepairService(ctx) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("helper settlement never reached")
	}
	before := r.state.Status == "stopped" && !p.enabled
	close(release)
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	if !before || r.state.Status != "running" || !r.state.ServiceMode || r.state.Mode != "global" || r.state.TunEnabled == nil || !*r.state.TunEnabled || r.liveSelection != "test" || !p.enabled || p.port != 9901 {
		t.Fatalf("incomplete runtime restore: %+v selection=%q proxy=%v", r.state, r.liveSelection, p.enabled)
	}
	if !s.recovery.desired || !s.recovery.proxyWanted || len(s.recovery.attempts) != 1 || s.config.Mode == "global" || s.config.Inbound.Tun.Enabled {
		t.Fatal("lost recovery or changed persisted config")
	}
}

func TestStopFailureFencesOriginalBeforeRollback(t *testing.T) {
	s, r, p := maintenanceFixture(t)
	r.failFirstStop = true
	tx := controlledTransaction{apply: func(context.Context) error { t.Fatal("started maintenance with unsettled stop"); return nil }, finish: func(bool) error { return nil }}
	s.SetServiceController(&controlledService{begin: func(context.Context) (ipc.ServiceTransaction, error) { return tx, nil }})
	if err := s.System().UninstallService(context.Background()); err == nil {
		t.Fatal("lost stop failure")
	}
	if r.stops != 2 || r.state.Status != "running" || !r.state.ServiceMode || !p.enabled || !s.recovery.desired {
		t.Fatal("unsettled stop lost original runtime")
	}
}

func TestUnsettledServiceOrUnreachableRollbackKeepsProxyOff(t *testing.T) {
	for _, unknown := range []bool{true, false} {
		s, r, p := maintenanceFixture(t)
		r.failRestore = !unknown
		tx := controlledTransaction{apply: func(context.Context) error { return errors.New("apply failed") }, finish: func(bool) error {
			if unknown {
				return ipc.ErrServiceOutcomeUnknown
			}
			return nil
		}}
		s.SetServiceController(&controlledService{begin: func(context.Context) (ipc.ServiceTransaction, error) { return tx, nil }})
		err := s.System().RepairService(context.Background())
		if err == nil || errors.Is(err, ipc.ErrServiceOutcomeUnknown) != unknown || p.enabled || r.state.Status == "running" {
			t.Fatalf("unexpected rollback outcome error=%v proxy=%v", err, p.enabled)
		}
	}
}

func TestServiceSetupRefusalPreservesRuntimeAndProxy(t *testing.T) {
	for _, action := range []string{"repair", "uninstall"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			s, remote := configured(t)
			ctrl := &fakeServiceController{installed: true, running: true, failOp: true}
			s.SetServiceController(ctrl)
			proxy := &fakeProxyForService{}
			s.SetProxyController(proxy)
			if err := (&Core{s}).Start(ctx); err != nil {
				t.Fatal(err)
			}
			if err := s.System().SetSysProxy(ctx, true); err != nil {
				t.Fatal(err)
			}
			s.config.Inbound.Tun.Enabled = true
			remote.state.ServiceMode = true
			op := s.System().RepairService
			if action == "uninstall" {
				op = s.System().UninstallService
			}
			if err := op(ctx); err == nil {
				t.Fatal("UAC refusal succeeded")
			}
			if remote.state.Status != "running" || !s.config.Inbound.Tun.Enabled || !proxy.enabled || !s.recovery.desired {
				t.Fatalf("refusal disrupted original runtime: state=%+v tun=%v proxy=%v desired=%v", remote.state, s.config.Inbound.Tun.Enabled, proxy.enabled, s.recovery.desired)
			}
		})
	}
}

func TestServiceRelaunchFailureRestoresUserCore(t *testing.T) {
	ctx := context.Background()
	s, remote := configured(t)
	s.SetServiceController(&fakeServiceController{})
	proxy := &fakeProxyForService{enabled: true}
	s.SetProxyController(proxy)
	if err := (&Core{s}).Start(ctx); err != nil {
		t.Fatal(err)
	}
	s.SetServiceRestarter(func(bool, bool) error { return errors.New("failed to relaunch GUI") })
	if err := s.System().InstallService(ctx); err == nil {
		t.Fatal("launch failure suppressed")
	}
	if remote.state.Status != "running" || !proxy.enabled || !s.recovery.desired {
		t.Fatal("launch failure lost prior running state")
	}
}

func TestOwnedProxyIsConfirmedBeforeRelaunch(t *testing.T) {
	s, _, p := maintenanceFixture(t)
	s.SetServiceController(&fakeServiceController{})
	s.SetServiceRestarter(func(_, restore bool) error {
		if !restore || !p.enabled || p.port != 9901 {
			t.Errorf("replacement was offered a proxy that its parent had not restored: %+v", p)
		}
		return errors.New("candidate startup failed")
	})
	if err := s.System().RepairService(context.Background()); err == nil || !p.enabled {
		t.Fatalf("lost rollback ownership: err=%v proxy=%+v", err, p)
	}
}

func TestCommittedServiceWithLostChildKeepsOriginalGUIInControl(t *testing.T) {
	s, r, p := maintenanceFixture(t)
	s.SetServiceController(&fakeServiceController{})
	var quit bool
	s.SetServiceRelauncher(func(context.Context, ServiceHandoff) (func(bool) error, error) {
		return func(commit bool) error {
			if !commit {
				t.Error("unexpected rollback after commit")
			}
			return errors.New("lost final child acknowledgement")
		}, nil
	}, func() { quit = true })
	err := s.System().RepairService(context.Background())
	if err == nil || quit || !p.enabled || s.proxy != p || !s.recovery.desired || r.state.Status != "running" {
		t.Fatal("a committed SCM action lost the surviving GUI or its proxy")
	}
}

func TestCandidateRefusesStaleInstanceOrProxyBeforeCommit(t *testing.T) {
	s, _, p := maintenanceFixture(t)
	offer := ServiceHandoff{Running: true, InstanceID: "original", Port: 9901}
	if err := s.ConfirmServiceHandoff(context.Background(), offer); err != nil {
		t.Fatal(err)
	}
	offer.InstanceID = "replacement"
	if err := s.ConfirmServiceHandoff(context.Background(), offer); err == nil {
		t.Fatal("accepted replaced instance")
	}
	offer.InstanceID, offer.Proxy = "original", true
	p.enabled = false
	if err := s.ConfirmServiceHandoff(context.Background(), offer); err == nil || p.enabled {
		t.Fatal("candidate reclaimed a changed proxy")
	}
}
