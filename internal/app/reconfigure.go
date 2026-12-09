package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"ferry/internal/ipc"
	"ferry/internal/netmon"
	"ferry/internal/spec"
)

// Called with session.mu held. A failed live refresh restarts the previous
// configuration; the persisted file changes only after the new core started.
func (s *Session) reconfigure(ctx context.Context, next savedSession) error {
	if ctx.Err() != nil {
		return errors.New("配置更改已取消")
	}
	if err := validateImportedConfig(next.Config); err != nil {
		return err
	}
	if err := s.preserveLegacyFile(); err != nil {
		return err
	}
	state, err := s.remote.Status(ctx)
	if err != nil {
		return errors.New("无法确认内核状态，配置未更改")
	}
	if state.Status == "starting" {
		return errors.New("内核正在启动，请稍后重试")
	}
	if state.Status != "running" {
		return s.commit(next)
	}
	if len(next.Config.Nodes) == 0 && len(next.Declarations.HiddenNodes) > 0 {
		return errors.New("过滤后没有可用节点，已保留运行中的配置")
	}
	previous, err := s.runningConfig(ctx, state)
	if err != nil {
		return err
	}
	if len(next.Config.Nodes) == 0 {
		return s.stopForEmptyConfig(ctx, next, previous)
	}
	if err := s.remote.Stop(ctx); err != nil {
		return err
	}
	if err := s.startConfig(ctx, next.Config); err != nil {
		return s.rollbackRunning(previous, err)
	}
	if err := s.restoreSelections(ctx, next.Config, next.Selected); err != nil {
		return s.rollbackRunning(previous, err)
	}
	if err := ctx.Err(); err != nil {
		return s.rollbackRunning(previous, err)
	}
	if err := s.commit(next); err != nil {
		return s.rollbackRunning(previous, err)
	}
	return nil
}

func (s *Session) startConfig(ctx context.Context, config spec.RunSpec) error {
	return s.startConfigWith(ctx, config, s.remote.Start)
}

func (s *Session) startConfigWith(ctx context.Context, config spec.RunSpec, start func(context.Context, json.RawMessage) error) error {
	if config.DNS.AutoDHCPDNS && len(config.DNS.DHCPIntranet) == 0 {
		if items, err := netmon.DiscoverDHCPIntranet(); err == nil && len(items) > 0 {
			rules := make([]spec.DHCPIntranetRule, 0, len(items))
			for _, it := range items {
				rules = append(rules, spec.DHCPIntranetRule{
					Interface: it.Interface,
					ServerIP:  it.ServerIP,
					Suffixes:  it.Suffixes,
				})
			}
			config.DNS.DHCPIntranet = rules
		}
	}
	data, err := json.Marshal(config)
	if err != nil {
		return errors.New("无法生成内核配置")
	}
	return start(ctx, data)
}

type liveConfiguration struct {
	instanceID string
	config     spec.RunSpec
	selected   map[string]string
	service    bool
}

func (s *Session) runningConfig(ctx context.Context, state ipc.State) (liveConfiguration, error) {
	old := liveConfiguration{instanceID: state.CoreInstanceID, config: s.config, selected: desiredSelections(s.config, s.selected), service: state.ServiceMode}
	if state.Mode != "" {
		old.config.Mode = state.Mode
	}
	if state.TunEnabled != nil {
		old.config.Inbound.Tun.Enabled = *state.TunEnabled
	}
	if state.MixedPort != 0 {
		old.config.Inbound.MixedPort = state.MixedPort
	}
	if reader, ok := s.remote.(ipc.SelectionInspector); ok && len(old.selected) > 0 {
		actual, err := reader.CurrentSelections(ctx)
		if err != nil {
			return liveConfiguration{}, err
		}
		for group := range old.selected {
			if err := s.validateSelectionLocked(group, actual[group]); err != nil {
				return liveConfiguration{}, errors.New("无法确认重建前的节点选择")
			}
		}
		old.selected = actual
	}
	return old, nil
}

func (s *Session) restartPrevious(old liveConfiguration) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stop := s.remote.Stop
	if owned, ok := s.remote.(interface{ StopStarted(context.Context) error }); ok {
		stop = owned.StopStarted
	}
	if err := stop(ctx); err != nil {
		return errors.New("新配置应用失败且内核未能停止，请重试")
	}
	return s.startPrevious(ctx, old)
}

func (s *Session) startPrevious(ctx context.Context, old liveConfiguration) error {
	start := s.remote.Start
	if r, ok := s.remote.(interface {
		StartInMode(context.Context, json.RawMessage, bool) error
	}); ok {
		start = func(ctx context.Context, raw json.RawMessage) error { return r.StartInMode(ctx, raw, old.service) }
	}
	if err := s.startConfigWith(ctx, old.config, start); err != nil {
		return errors.New("原配置已保留，但内核恢复失败，请重新启动内核")
	}
	return s.restoreSelections(ctx, old.config, old.selected)
}

func (s *Session) rollbackRunning(old liveConfiguration, cause error) error {
	return errors.Join(cause, s.restartPrevious(old))
}

func (s *Session) stopForEmptyConfig(ctx context.Context, next savedSession, old liveConfiguration) error {
	undo, err := s.suspendOwnedProxy()
	if err != nil {
		return err
	}
	if err = s.remote.Stop(ctx); err != nil {
		return s.settleFailedStop(old, undo, err)
	}
	err = ctx.Err()
	if err == nil {
		err = s.commit(next)
	}
	if err != nil {
		if rollback := s.restartPrevious(old); rollback != nil {
			return errors.Join(err, rollback)
		}
		if undo != nil {
			return errors.Join(err, undo())
		}
		return err
	}
	s.recovery.desired, s.recovery.proxyWanted = false, false
	return nil
}

// Fence a timed-out stop before exposing its listener through the proxy again.
func (s *Session) settleFailedStop(old liveConfiguration, undo func() error, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := s.remote.Status(ctx)
	if err != nil {
		return errors.Join(cause, err)
	}
	if st.Status != "stopped" && (st.Status != "running" || st.CoreInstanceID != old.instanceID || st.ServiceMode != old.service) {
		return errors.Join(cause, errors.New("运行实例已变化，未重新接管系统代理"))
	}
	if err = s.remote.Stop(ctx); err != nil {
		return errors.Join(cause, err)
	}
	if err = s.startPrevious(ctx, old); err != nil {
		return errors.Join(cause, err)
	}
	if undo != nil {
		return errors.Join(cause, undo())
	}
	return cause
}

func (s *Session) suspendOwnedProxy() (func() error, error) {
	if s.proxy == nil {
		return nil, nil
	}
	if p, ok := s.proxy.(interface{ SuspendOwned() (func() error, error) }); ok {
		return p.SuspendOwned()
	}
	port, err := sceneProxyPort(s.proxy)
	if err != nil || port == 0 {
		return nil, err
	}
	if err = s.proxy.Disable(); err != nil {
		return nil, err
	}
	return func() error { return s.proxy.Enable(port) }, nil
}

func (s *Session) restoreSelections(ctx context.Context, cfg spec.RunSpec, selected map[string]string) error {
	for group, node := range desiredSelections(cfg, selected) {
		if err := s.remote.SelectNode(ctx, group, node); err != nil {
			return errors.New("无法恢复节点选择")
		}
	}
	return nil
}
