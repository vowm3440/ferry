package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"ferry/internal/ipc"
	"ferry/internal/spec"
)

type serviceChange struct {
	s              *Session
	tx             ipc.ServiceTransaction
	action         string
	original       savedSession
	state          ipc.State
	selected       map[string]string
	recovery       recoveryState
	ownedProxy     bool
	pausedProxy    bool
	triedStop      bool
	stopped        bool
	triedTarget    bool
	configChanged  bool
	target         ServiceHandoff
	finishRelaunch func(bool) error
}

func (s *Session) changeService(ctx context.Context, action string) error {
	s.serviceMu.Lock()
	defer s.serviceMu.Unlock()
	ctrl, err := s.System().requireServiceController()
	if err != nil {
		return err
	}
	tx, err := ctrl.Begin(ctx, action)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := &serviceChange{s: s, tx: tx, action: action}
	// Reacquiring the privileged transaction lock settles any earlier helper.
	c.setMaintenance(false)
	if err := c.capture(ctx); err != nil {
		finishErr := tx.Finish(false)
		if errors.Is(finishErr, ipc.ErrServiceOutcomeUnknown) {
			return c.fence(errors.Join(err, finishErr))
		}
		return errors.Join(err, finishErr)
	}
	if err := c.pause(ctx); err != nil {
		return c.rollback(err, false)
	}
	c.setMaintenance(true)
	err = tx.Apply(ctx)
	c.setMaintenance(false)
	if err != nil {
		return c.rollback(err, false)
	}
	if err := c.activate(ctx); err != nil {
		return c.rollback(err, false)
	}
	if err := ctx.Err(); err != nil {
		return c.rollback(err, false)
	}
	if err := tx.Finish(true); err != nil {
		return c.rollback(err, true)
	}
	return c.complete()
}

func (c *serviceChange) complete() error {
	s := c.s
	// Service and user cores store rule sets in different directories.
	s.invalidateRuleSetSyncLocked()
	s.recovery = c.recovery
	if c.finishRelaunch == nil {
		return nil
	}
	// SCM has committed. If the child dies here the existing GUI remains in
	// control of the committed core, with its original proxy journal.
	s.recovery.desired, s.recovery.proxyWanted = c.target.Running, c.target.Proxy
	if err := c.finishRelaunch(true); err != nil {
		return err
	}
	if handoff, ok := s.remote.(interface{ HandOffService() }); ok {
		handoff.HandOffService()
	}
	s.proxyMu.Lock()
	s.proxy = nil
	s.proxyMu.Unlock()
	if s.serviceQuit != nil {
		s.serviceQuit()
	}
	return nil
}

func (c *serviceChange) capture(ctx context.Context) error {
	// Fencing an unknown helper outcome needs these even if Status fails.
	c.recovery = c.s.recovery
	c.recovery.attempts = slices.Clone(c.recovery.attempts)
	if c.s.proxy != nil {
		owned, _, err := c.s.proxy.Status()
		if err != nil {
			return err
		}
		c.ownedProxy = owned
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	st, err := c.s.remote.Status(ctx)
	if err != nil {
		return err
	}
	if st.Status == "error" && !st.ServiceMode {
		if err := c.clearLocalError(ctx); err != nil {
			return err
		}
		st, err = c.s.remote.Status(ctx)
		if err != nil {
			return err
		}
		c.stopped = st.Status == "stopped"
	}
	if st.Status != "running" && st.Status != "stopped" {
		return errors.New("无法确认内核运行状态，请稍后重试")
	}
	c.original, c.state = c.s.snapshot(), st
	c.selected = maps.Clone(c.original.Selected)
	if st.Status == "running" {
		if inspect, ok := c.s.remote.(ipc.SelectionInspector); ok {
			c.selected, err = inspect.CurrentSelections(ctx)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *serviceChange) clearLocalError(ctx context.Context) error {
	stop := c.s.remote.Stop
	if local, ok := c.s.remote.(interface{ StopLocalError(context.Context) error }); ok {
		stop = local.StopLocalError
	} else if owner, ok := c.s.remote.(interface{ StopStarted(context.Context) error }); ok {
		stop = owner.StopStarted
	}
	return stop(ctx)
}

func (c *serviceChange) pause(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.state.Status == "running" {
		c.triedStop = true
		if err := c.s.remote.Stop(ctx); err != nil {
			if c.ownedProxy {
				c.pausedProxy = true
				return errors.Join(err, pauseServiceProxy(c.s.proxy))
			}
			return err
		}
		c.stopped = true
	} else if owner, ok := c.s.remote.(interface{ StopStarted(context.Context) error }); ok && !c.stopped {
		if err := owner.StopStarted(ctx); err != nil {
			return err
		}
	}
	if c.ownedProxy {
		c.pausedProxy = true
		if err := pauseServiceProxy(c.s.proxy); err != nil {
			return err
		}
	}
	c.s.recovery = recoveryState{}
	return nil
}

func (c *serviceChange) setMaintenance(on bool) {
	if m, ok := c.s.remote.(ServiceMaintenanceController); ok {
		m.SetMaintenance(on)
	}
}

func (c *serviceChange) runtimeConfig() spec.RunSpec {
	cfg := c.original.Config
	if c.state.Status == "running" {
		if c.state.Mode != "" {
			cfg.Mode = c.state.Mode
		}
		if c.state.TunEnabled != nil {
			cfg.Inbound.Tun.Enabled = *c.state.TunEnabled
		}
		if c.state.MixedPort != 0 {
			cfg.Inbound.MixedPort = c.state.MixedPort
		}
	}
	return cfg
}

func (c *serviceChange) activate(ctx context.Context) error {
	service := c.action != "uninstall-service"
	cfg := c.runtimeConfig()
	if !service {
		cfg.Inbound.Tun.Enabled = false
		if c.original.Config.Inbound.Tun.Enabled {
			next := c.s.snapshot()
			next.Config.Inbound.Tun.Enabled = false
			if err := c.s.commit(next); err != nil {
				return err
			}
			c.configChanged = true
		}
	}
	relaunch := service && c.s.serviceRelaunch != nil
	run := c.state.Status == "running" || relaunch && len(cfg.Nodes) > 0
	if run {
		c.triedTarget = true
		if err := c.start(ctx, cfg, service); err != nil {
			return err
		}
		if c.ownedProxy {
			if err := resumeServiceProxy(c.s.proxy, int(cfg.Inbound.MixedPort)); err != nil {
				return err
			}
			on, _, err := c.s.proxy.Status()
			if err != nil {
				return err
			}
			c.target.Proxy = on
		}
	}
	if relaunch {
		var err error
		c.finishRelaunch, err = c.s.serviceRelaunch(ctx, c.target)
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *serviceChange) start(ctx context.Context, cfg spec.RunSpec, service bool) error {
	start := c.s.remote.Start
	if router, ok := c.s.remote.(interface {
		StartInMode(context.Context, json.RawMessage, bool) error
	}); ok {
		start = func(ctx context.Context, data json.RawMessage) error { return router.StartInMode(ctx, data, service) }
	}
	if err := sendStartupConfig(ctx, startupConfig(cfg), start); err != nil {
		return err
	}
	// Live selections can differ from the saved selection in an adopted GUI.
	if err := c.s.restoreSelections(ctx, cfg, filterValidSelections(cfg, c.selected)); err != nil {
		return err
	}
	st, err := c.s.remote.Status(ctx)
	if err != nil {
		return err
	}
	if st.Status != "running" || st.ServiceMode != service {
		return errors.New("无法确认所需模式的内核已运行")
	}
	if st.MixedPort != 0 && st.MixedPort != cfg.Inbound.MixedPort || st.TunEnabled != nil && *st.TunEnabled != cfg.Inbound.Tun.Enabled || st.Mode != "" && st.Mode != cfg.Mode {
		return errors.New("内核运行配置与维护目标不符")
	}
	c.target = ServiceHandoff{Running: true, InstanceID: st.CoreInstanceID, Port: cfg.Inbound.MixedPort}
	return nil
}

func (c *serviceChange) rollback(cause error, helperFinished bool) error {
	if c.finishRelaunch != nil {
		cause = errors.Join(cause, c.finishRelaunch(false))
	}
	if helperFinished && errors.Is(cause, ipc.ErrServiceOutcomeUnknown) {
		return c.fence(cause)
	}
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 15*time.Second)
	stopErr := c.stopTarget(stopCtx)
	stopCancel()
	if !helperFinished {
		c.setMaintenance(true)
		cause = errors.Join(cause, c.tx.Finish(false))
		c.setMaintenance(false)
	}
	c.s.recovery = c.recovery
	if c.configChanged {
		cause = errors.Join(cause, c.s.commit(c.original))
	}
	// Settling the elevated worker can outlast the original request deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if stopErr != nil && !errors.Is(cause, ipc.ErrServiceOutcomeUnknown) && c.action != "uninstall-service" {
		if owner, ok := c.s.remote.(interface{ ConfirmServiceRetired(context.Context) error }); ok {
			cause = errors.Join(cause, stopErr)
			stopErr = owner.ConfirmServiceRetired(ctx)
		}
	}
	if errors.Is(cause, ipc.ErrServiceOutcomeUnknown) || stopErr != nil {
		if errors.Is(cause, ipc.ErrServiceOutcomeUnknown) {
			return c.fence(errors.Join(cause, stopErr))
		}
		return errors.Join(cause, stopErr)
	}
	return c.restoreOriginal(ctx, cause)
}

func (c *serviceChange) fence(cause error) error {
	c.setMaintenance(true)
	c.s.recovery = c.recovery
	if c.ownedProxy {
		return errors.Join(cause, pauseServiceProxy(c.s.proxy))
	}
	return cause
}

func (c *serviceChange) restoreOriginal(ctx context.Context, cause error) error {
	if !c.triedStop {
		return cause
	}
	if !c.stopped {
		// A cancelled HTTP request can leave Stop queued on the host. Fence it
		// with an independent deadline before restarting or restoring WinINet.
		if err := c.s.remote.Stop(ctx); err != nil {
			return errors.Join(cause, err)
		}
	}
	cfg := c.runtimeConfig()
	if err := c.start(ctx, cfg, c.state.ServiceMode); err != nil {
		return errors.Join(cause, err)
	}
	if c.ownedProxy && c.pausedProxy {
		return errors.Join(cause, resumeServiceProxy(c.s.proxy, int(cfg.Inbound.MixedPort)))
	}
	return cause
}

func (c *serviceChange) stopTarget(ctx context.Context) error {
	if !c.triedTarget {
		return nil
	}
	var proxyErr error
	if c.ownedProxy {
		proxyErr = pauseServiceProxy(c.s.proxy)
	}
	stop := c.s.remote.Stop
	if owned, ok := c.s.remote.(interface{ StopStarted(context.Context) error }); ok {
		stop = owned.StopStarted
	}
	return errors.Join(proxyErr, stop(ctx))
}

func pauseServiceProxy(proxy ProxyController) error {
	if p, ok := proxy.(interface{ PauseForService() error }); ok {
		return p.PauseForService()
	}
	return proxy.Disable()
}

func resumeServiceProxy(proxy ProxyController, port int) error {
	if p, ok := proxy.(interface{ ResumeAfterService(int) error }); ok {
		return p.ResumeAfterService(port)
	}
	return proxy.Enable(port)
}
