package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"testing"

	"ferry/internal/ipc"
)

type repairRemote struct {
	*remoteFixture
	statusErr   error
	maintaining bool
	stops       int
	stuck       bool
}

func (r *repairRemote) Status(ctx context.Context) (ipc.State, error) {
	if r.statusErr != nil {
		return ipc.State{}, r.statusErr
	}
	return r.remoteFixture.Status(ctx)
}
func (r *repairRemote) SetMaintenance(on bool) { r.maintaining = on }
func (r *repairRemote) StopStarted(ctx context.Context) error {
	r.stops++
	if r.stuck {
		return nil
	}
	return r.remoteFixture.Stop(ctx)
}

func TestStartRequiresConfirmedStatus(t *testing.T) {
	for _, status := range []string{"offline", "starting", "running"} {
		t.Run(status, func(t *testing.T) {
			s, base := configured(t)
			r := &repairRemote{remoteFixture: base}
			s.remote = r
			r.state.Status = status
			if status == "offline" {
				r.statusErr = errors.New("transport failed")
			}
			err := (&Core{s}).Start(t.Context())
			if r.starts != 0 || status == "offline" && !errors.Is(err, r.statusErr) ||
				status == "starting" && (err == nil || err.Error() != "内核正在启动，请稍后重试") || status == "running" && err != nil {
				t.Fatalf("starts=%d, err=%v", r.starts, err)
			}
		})
	}
}

func TestStatusOnlyPreservesSafeMessage(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("private path: %w", ipc.NewUserError("检查服务\n状态")), "检查服务状态"},
		{errors.New("worker secret"), "内核连接已断开，请重新启动"},
	} {
		s, base := configured(t)
		s.remote = &repairRemote{remoteFixture: base, statusErr: tc.err}
		if st := (&Core{s}).Status(t.Context()); st.Status != "error" || st.Error != tc.want {
			t.Fatalf("status=%+v", st)
		}
	}
}

func TestTunStartRequiresHealthyServiceBeforeStarting(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ctrl  *fakeServiceController
		want  string
		wakes int
	}{
		{"absent", &fakeServiceController{}, "TUN 模式需要安装系统服务，请先安装服务", 0},
		{"foreign", &fakeServiceController{installed: true, running: true, needsRepair: true}, "当前 TUN 配置需要系统服务，但已安装的服务与此版本 Ferry 不匹配。请修复系统服务，或关闭 TUN 后使用普通代理模式", 0},
		{"wake failed", &fakeServiceController{installed: true, failWake: true}, "系统服务未运行或需要更新，请先启动或修复系统服务", 1},
		{"wake succeeded", &fakeServiceController{installed: true}, "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, r := configured(t)
			s.SetServiceController(tc.ctrl)
			s.config.Inbound.Tun.Enabled = true
			err := (&Core{s}).Start(t.Context())
			if tc.want == "" {
				if err != nil || r.starts != 1 {
					t.Fatalf("starts=%d err=%v", r.starts, err)
				}
			} else if err == nil || err.Error() != tc.want || r.starts != 0 || r.state.Status != "stopped" || s.recovery.desired {
				t.Fatalf("err=%v starts=%d state=%+v", err, r.starts, r.state)
			}
			if tc.ctrl.wakeCalls != tc.wakes {
				t.Fatalf("wakes=%d", tc.ctrl.wakeCalls)
			}
		})
	}
}

func TestRepairObsoleteGUIBinding(t *testing.T) {
	for _, status := range []string{"stopped", "error"} {
		t.Run(status, func(t *testing.T) {
			s, base := configured(t)
			r := &repairRemote{remoteFixture: base}
			s.remote = r
			r.state.Status = status
			s.config.Inbound.Tun.Enabled = true
			s.selected = map[string]string{"old": "retired", "proxy": "test"}
			ctrl := &fakeServiceController{installed: true, running: true, needsRepair: true}
			s.SetServiceController(ctrl)
			s.SetServiceRestarter(func(bool, bool) error { return nil })
			if err := s.System().RepairService(t.Context()); err != nil {
				t.Fatal(err)
			}
			if ctrl.needsRepair || !r.state.ServiceMode || r.state.Status != "running" || r.starts != 1 || r.state.TunEnabled == nil || !*r.state.TunEnabled {
				t.Fatalf("repair did not activate service: %+v", r.state)
			}
			if !maps.Equal(r.selections, map[string]string{"proxy": "test"}) {
				t.Fatalf("restored selections=%v", r.selections)
			}
			if r.stops != 1 {
				t.Fatalf("local cleanup count=%d", r.stops)
			}
		})
	}
}

func TestDisableTunLeavesObsoleteServiceAlone(t *testing.T) {
	s, r := configured(t)
	ctrl := &fakeServiceController{installed: true, running: true, needsRepair: true}
	s.SetServiceController(ctrl)
	s.config.Inbound.Tun.Enabled = true
	rev := s.revision
	if err := s.System().SetTun(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if s.config.Inbound.Tun.Enabled || s.revision == rev || !ctrl.running || !ctrl.needsRepair || ctrl.wakeCalls != 0 || r.starts != 0 {
		t.Fatal("TUN disable did not stay local")
	}
}

func TestRepairRejectsUnsettledOrServiceError(t *testing.T) {
	for _, tc := range []struct {
		status  string
		service bool
		stops   int
	}{{"error", true, 0}, {"starting", false, 0}, {"error", false, 1}} {
		s, base := configured(t)
		r := &repairRemote{remoteFixture: base, stuck: true}
		s.remote = r
		r.state.Status, r.state.ServiceMode = tc.status, tc.service
		ctrl := &fakeServiceController{installed: true, needsRepair: true}
		s.SetServiceController(ctrl)
		if err := s.System().RepairService(t.Context()); err == nil || !ctrl.needsRepair || r.stops != tc.stops {
			t.Fatalf("%+v: err=%v stops=%d", tc, err, r.stops)
		}
	}
}

func TestCaptureFailureFencesUnknownServiceOutcome(t *testing.T) {
	s, base := configured(t)
	s.recovery.desired = true
	r := &repairRemote{remoteFixture: base, statusErr: errors.New("transport")}
	s.remote = r
	p := &fakeProxyForService{enabled: true}
	s.SetProxyController(p)
	s.SetServiceController(&controlledService{begin: func(context.Context) (ipc.ServiceTransaction, error) {
		return controlledTransaction{apply: func(context.Context) error { t.Fatal("unconfirmed state reached Apply"); return nil }, finish: func(commit bool) error {
			if commit {
				t.Fatal("committed failed capture")
			}
			return ipc.ErrServiceOutcomeUnknown
		}}, nil
	}})
	err := s.System().RepairService(t.Context())
	if !errors.Is(err, r.statusErr) || !errors.Is(err, ipc.ErrServiceOutcomeUnknown) || !r.maintaining || p.enabled || !s.recovery.desired || r.stops != 0 {
		t.Fatalf("err=%v maintaining=%t proxy=%t desired=%t stops=%d", err, r.maintaining, p.enabled, s.recovery.desired, r.stops)
	}
}

func TestTunStatusPrefersLiveFlagOverSavedSetting(t *testing.T) {
	for _, tc := range []struct {
		saved bool
		live  *bool
		want  bool
	}{
		{true, boolPtr(false), false}, {false, boolPtr(true), true}, {true, nil, true}, {false, nil, false},
	} {
		s, r := configured(t)
		s.config.Inbound.Tun.Enabled = tc.saved
		r.state = ipc.State{Status: "running", ServiceMode: true, TunEnabled: tc.live}
		st, err := s.System().TunStatus(t.Context())
		if err != nil || st.Enabled != tc.saved || st.Running != tc.want {
			t.Fatalf("%+v: status=%+v err=%v", tc, st, err)
		}
	}
}

type resumedDuringCleanup struct{ *transactionRemote }

func (r resumedDuringCleanup) StopStarted(context.Context) error {
	r.state.Status = "running"
	return nil
}

func TestRepairRetriesStopIfCoreResumedDuringCleanup(t *testing.T) {
	s, r, p := maintenanceFixture(t)
	r.state.Status = "error"
	r.state.ServiceMode = false
	r.state.TunEnabled = boolPtr(false)
	r.failFirstStop = true
	s.remote = resumedDuringCleanup{r}
	s.SetServiceController(&fakeServiceController{installed: true, needsRepair: true})
	if err := s.System().RepairService(t.Context()); !errors.Is(err, context.DeadlineExceeded) || r.stops != 2 || !p.enabled || r.state.Status != "running" {
		t.Fatalf("failed to settle resumed host: err=%v stops=%d proxy=%v state=%s", err, r.stops, p.enabled, r.state.Status)
	}
}
