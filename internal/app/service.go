package app

import (
	"context"
	"errors"
	"ferry/internal/ipc"
	"slices"
)

type ServiceStatus struct {
	Installed   bool   `json:"installed"`
	Running     bool   `json:"running"`
	NeedsRepair bool   `json:"needsRepair,omitempty"`
	StartType   string `json:"startType"`
	Version     string `json:"version"`
}

type TunStatus struct {
	Enabled     bool     `json:"enabled"`
	Running     bool     `json:"running"`
	Stack       string   `json:"stack"`
	StrictRoute bool     `json:"strictRoute"`
	Excludes    []string `json:"excludes"`
	Error       string   `json:"error,omitempty"`
}

type ServiceController interface {
	Status() (ServiceStatus, error)
	Begin(context.Context, string) (ipc.ServiceTransaction, error)
}

type ServiceWakeController interface {
	EnsureRunning() error
}

func (s *Session) SetServiceController(ctrl ServiceController) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serviceCtrl = ctrl
}

func (s *Session) SetServiceRestarter(fn func(startCore, restoreProxy bool) error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fn == nil {
		s.serviceRelaunch = nil
		return
	}
	s.serviceRelaunch = func(_ context.Context, offer ServiceHandoff) (func(bool) error, error) {
		return nil, fn(offer.Running, offer.Proxy)
	}
	s.serviceQuit = nil
}

func (s *Session) AutoStartAfterServiceInstall(ctx context.Context, restoreProxy bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.config.Nodes) == 0 {
		return nil
	}
	st, err := s.remote.Status(ctx)
	if err != nil {
		return err
	}
	if st.Status == "stopped" {
		c := serviceChange{s: s, selected: s.selected}
		if err := c.start(ctx, s.config, true); err != nil {
			return err
		}
		st, err = s.remote.Status(ctx)
	}
	if err != nil || st.Status != "running" || !st.ServiceMode {
		return errors.New("无法确认系统服务内核已恢复")
	}
	s.recovery.desired = true
	s.recovery.attempts = nil
	if restoreProxy && s.proxy != nil {
		port := st.MixedPort
		if port == 0 {
			port = s.config.Inbound.MixedPort
		}
		if err := resumeServiceProxy(s.proxy, int(port)); err != nil {
			return err
		}
		s.recovery.proxyWanted, _, err = s.proxy.Status()
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *System) ServiceStatus(context.Context) (ServiceStatus, error) {
	s.session.mu.Lock()
	ctrl := s.session.serviceCtrl
	s.session.mu.Unlock()
	if ctrl == nil {
		return ServiceStatus{StartType: "disabled"}, nil
	}
	return ctrl.Status()
}

func (s *System) TunStatus(ctx context.Context) (TunStatus, error) {
	s.session.mu.Lock()
	tun := s.session.config.Inbound.Tun
	state := s.session.state(ctx)
	s.session.mu.Unlock()
	excludes := slices.Clone(tun.Excludes)
	if excludes == nil {
		excludes = []string{}
	}
	live := tun.Enabled // Older hosts omit the live flag.
	if state.TunEnabled != nil {
		live = *state.TunEnabled
	}
	return TunStatus{
		Enabled:     tun.Enabled,
		Running:     live && state.Status == "running" && state.ServiceMode,
		Stack:       tun.Stack,
		StrictRoute: tun.StrictRoute,
		Excludes:    excludes,
	}, nil
}

func (s *System) InstallService(ctx context.Context) error {
	return s.session.changeService(ctx, "install-service")
}
func (s *System) RepairService(ctx context.Context) error {
	return s.session.changeService(ctx, "repair-service")
}
func (s *System) UninstallService(ctx context.Context) error {
	return s.session.changeService(ctx, "uninstall-service")
}

type ServiceMaintenanceController interface{ SetMaintenance(bool) }

func (s *Session) SetServiceRelauncher(fn ServiceRelauncher, quit func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serviceRelaunch, s.serviceQuit = fn, quit
}

func (s *System) SetTun(ctx context.Context, on bool) error {
	ctrl, err := s.requireServiceController()
	if err != nil {
		return err
	}
	if err := ensureTunService(ctrl, on); err != nil {
		return err
	}
	return s.applyTun(ctx, on)
}

func ensureTunService(ctrl ServiceController, enabled bool) error {
	if !enabled {
		return nil
	}
	var status ServiceStatus
	var err error
	if ctrl != nil {
		status, err = ctrl.Status()
	}
	if err == nil && status.Installed && !status.Running && !status.NeedsRepair {
		if wake, ok := ctrl.(ServiceWakeController); ok && wake.EnsureRunning() == nil {
			status, err = ctrl.Status()
		}
	}
	switch {
	case err != nil:
		return errors.New("无法确认系统服务状态，请重新检测")
	case !status.Installed:
		return errors.New("TUN 模式需要安装系统服务，请先安装服务")
	case status.NeedsRepair:
		return errors.New("当前 TUN 配置需要系统服务，但已安装的服务与此版本 Ferry 不匹配。请修复系统服务，或关闭 TUN 后使用普通代理模式")
	case !status.Running:
		return errors.New("系统服务未运行或需要更新，请先启动或修复系统服务")
	}
	return nil
}

func (s *System) requireServiceController() (ServiceController, error) {
	s.session.mu.Lock()
	ctrl := s.session.serviceCtrl
	s.session.mu.Unlock()
	if ctrl == nil {
		return nil, errors.New("当前运行环境不支持系统服务管理")
	}
	return ctrl, nil
}

func (s *System) applyTun(ctx context.Context, on bool) error {
	s.session.mu.Lock()
	next := s.session.snapshot()
	next.Config.Inbound.Tun.Enabled = on
	if err := s.session.reconfigure(ctx, next); err != nil {
		s.session.mu.Unlock()
		return err
	}
	sceneStatus, emitScene := s.session.markSceneManualOverrideLocked()
	s.session.mu.Unlock()
	s.session.emitSceneStatus(sceneStatus, emitScene)
	return nil
}
