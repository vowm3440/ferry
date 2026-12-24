package app

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"ferry/internal/ipc"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

type Core struct{ session *Session }

func (c *Core) AdFilterSnapshot(ctx context.Context) (telemetry.AdFilterSnapshot, error) {
	c.session.mu.Lock()
	config := c.session.declaredSnapshot().Config
	c.session.mu.Unlock()
	fallback := configAdFilterSnapshot(config)
	state, err := c.session.remote.Status(ctx)
	if err != nil || state.Status != "running" {
		return fallback, nil
	}
	reader, ok := c.session.remote.(ipc.AdFilterSnapshotter)
	if !ok {
		return fallback, nil
	}
	snapshot, err := reader.AdFilterSnapshot(ctx)
	if err != nil {
		return telemetry.AdFilterSnapshot{}, err
	}
	snapshot.Mode = config.EffectiveAdMode()
	snapshot.Categories = config.EffectiveAdCategories()
	if snapshot.Categories == nil {
		snapshot.Categories = []string{}
	}
	return snapshot, nil
}

func (c *Core) Status(ctx context.Context) ipc.State {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	return c.session.state(ctx)
}

func (c *Core) Configure(ctx context.Context, specJSON string) error {
	if len(specJSON) > spec.MaxBytes {
		return errors.New("配置过大")
	}
	config, err := spec.Decode([]byte(specJSON))
	if err != nil {
		return errors.New("配置无效，请检查节点、端口与支持的字段")
	}
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	if c.session.tunHealing {
		return errTunRecoveryInProgress
	}
	if err := c.session.requireStopped(ctx, "请先停止内核，再导入配置"); err != nil {
		return err
	}
	next := c.session.snapshot()
	next.Config = config
	next.DeveloperAssets = declaredDeveloperAssets(config)
	next.Declarations = referenceDeclarations{}
	next.Settings = fromSpec(next.Settings, config)
	next.Subs = []savedSubscription{} // a developer configuration replaces imported nodes.
	next.Selected = map[string]string{}
	next.Favorites = map[string]bool{}
	return c.session.commit(next)
}

func (c *Core) Start(ctx context.Context) error {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	if c.session.tunHealing {
		return errTunRecoveryInProgress
	}
	if err := c.start(ctx); err != nil {
		return err
	}
	c.session.recovery.desired = true
	c.session.recovery.attempts = nil
	if c.session.settings.SysProxyOnStart && c.session.proxy != nil {
		if err := c.session.proxy.Enable(int(c.session.config.Inbound.MixedPort)); err != nil {
			return err
		}
		c.session.recovery.proxyWanted = true
	}
	return nil
}

func (c *Core) start(ctx context.Context) error {
	st, err := c.session.remote.Status(ctx)
	if err != nil {
		return err
	}
	switch st.Status {
	case "running":
		return nil
	case "starting":
		return errors.New("内核正在启动，请稍后重试")
	case "stopped", "error":
	default:
		return errors.New("内核状态无效")
	}
	if len(c.session.config.Nodes) == 0 {
		return errors.New("请先在「订阅」页导入节点")
	}
	if err := c.session.checkStartupBridge(); err != nil {
		return err
	}
	if err := c.session.startConfig(ctx, c.session.config); err != nil {
		return err
	}
	if err := c.session.restoreStartupSelections(ctx); err != nil {
		rollback, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		stop := c.session.remote.Stop
		if owned, ok := c.session.remote.(interface{ StopStarted(context.Context) error }); ok {
			stop = owned.StopStarted
		}
		return errors.Join(err, stop(rollback))
	}
	return nil
}

// Only discard obsolete explicit choices once the restored member is confirmed.
func (s *Session) restoreStartupSelections(ctx context.Context) error {
	valid := filterValidSelections(s.config, s.selected)
	if err := s.restoreSelections(ctx, s.config, valid); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if maps.Equal(valid, s.selected) {
		return nil
	}
	next := s.snapshot()
	next.Selected = valid
	return s.commit(next)
}

func (c *Core) Stop(ctx context.Context) error {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	if c.session.tunHealing {
		return errTunRecoveryInProgress
	}
	err := c.session.remote.Stop(ctx)
	stopped := err == nil
	if !stopped {
		state, statusErr := c.session.remote.Status(ctx)
		stopped = statusErr == nil && state.Status == "stopped"
		err = errors.Join(err, statusErr)
	}
	var proxyErr error
	if c.session.proxy != nil {
		proxyErr = c.session.proxy.Disable()
		if proxyErr == nil {
			c.session.recovery.proxyWanted = false
		}
	}
	if stopped {
		c.session.recovery.desired = false
	}
	return errors.Join(err, proxyErr)
}

func (c *Core) Restart(ctx context.Context) error {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	if c.session.tunHealing {
		return errTunRecoveryInProgress
	}
	if err := c.session.remote.Stop(ctx); err != nil {
		return err
	}
	if err := c.start(ctx); err != nil {
		return errors.Join(err, c.disableProxyAfterRestartFailure())
	}
	c.session.recovery.desired = true
	c.session.recovery.attempts = nil
	if c.session.settings.SysProxyOnStart && c.session.proxy != nil {
		if err := c.session.proxy.Enable(int(c.session.config.Inbound.MixedPort)); err != nil {
			return err
		}
		c.session.recovery.proxyWanted = true
	}
	return nil
}

func (c *Core) disableProxyAfterRestartFailure() error {
	if c.session.proxy == nil {
		return nil
	}
	if err := c.session.proxy.Disable(); err != nil {
		return err
	}
	c.session.recovery.proxyWanted = false
	return nil
}

func (c *Core) SetMode(ctx context.Context, mode string) error {
	if mode != "rule" && mode != "global" && mode != "direct" {
		return errors.New("代理模式无效")
	}
	c.session.mu.Lock()
	if c.session.tunHealing {
		c.session.mu.Unlock()
		return errTunRecoveryInProgress
	}
	status, err := c.session.knownStatus(ctx)
	if err != nil {
		c.session.mu.Unlock()
		return err
	}
	if status == "starting" {
		c.session.mu.Unlock()
		return errors.New("内核正在启动，请稍后重试")
	}
	running := status == "running"
	if running {
		if err := c.session.remote.SetMode(ctx, mode); err != nil {
			c.session.mu.Unlock()
			return err
		}
	}
	next := c.session.snapshot()
	next.Config.Mode = mode
	if err := c.session.commit(next); err != nil {
		if running {
			if rollback := c.session.remote.SetMode(ctx, c.session.config.Mode); rollback != nil {
				c.session.mu.Unlock()
				return errors.New("模式保存失败，内核回退失败，请停止后重试")
			}
		}
		c.session.mu.Unlock()
		return err
	}
	sceneStatus, emitScene := c.session.markSceneManualOverrideLocked()
	c.session.mu.Unlock()
	c.session.emitSceneStatus(sceneStatus, emitScene)
	return nil
}

func (c *Core) SelectNode(ctx context.Context, groupID, nodeID string) error {
	s := c.session
	s.mu.Lock()
	if s.tunHealing {
		s.mu.Unlock()
		return errTunRecoveryInProgress
	}
	if err := s.changeSelection(ctx, groupID, nodeID); err != nil {
		s.mu.Unlock()
		return err
	}
	sceneStatus, emit := s.markSceneManualOverrideLocked()
	s.mu.Unlock()
	s.emitSceneStatus(sceneStatus, emit)
	return nil
}

func (s *Session) changeSelection(ctx context.Context, groupID, nodeID string) error {
	if s.tunHealing {
		return errTunRecoveryInProgress
	}
	if err := s.validateSelectionLocked(groupID, nodeID); err != nil {
		return err
	}
	// A previous selection can predate the bridge guard. Allow switching away.
	if _, missing := s.nodeBridgeStatus(s.config, nodeID); missing != "" {
		return bridgeRequiredError(missing)
	}
	status, err := s.knownStatus(ctx)
	if err != nil {
		return err
	}
	if status == "starting" {
		return errors.New("内核正在启动，请稍后重试")
	}
	before := ""
	if status == "running" {
		before, err = s.previousSelection(ctx, groupID)
		if err != nil {
			return err
		}
		if err = s.remote.SelectNode(ctx, groupID, nodeID); err != nil {
			return s.undoSelection(groupID, before, err)
		}
	}
	next := s.snapshot()
	if next.Selected == nil {
		next.Selected = map[string]string{}
	}
	next.Declarations.choose(groupID, nodeID)
	next.Selected[groupID] = nodeID
	if err = s.commit(next); err != nil && before != "" {
		return s.undoSelection(groupID, before, err)
	}
	return err
}

func (s *Session) previousSelection(ctx context.Context, groupID string) (string, error) {
	if reader, ok := s.remote.(ipc.SelectionInspector); ok {
		live, err := reader.CurrentSelections(ctx)
		if err != nil {
			return "", err
		}
		if err = s.validateSelectionLocked(groupID, live[groupID]); err != nil {
			return "", errors.New("无法确认修改前的运行节点")
		}
		return live[groupID], nil
	}
	return desiredSelections(s.config, s.selected)[groupID], nil
}

func (s *Session) undoSelection(groupID, previous string, cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return errors.Join(cause, s.remote.SelectNode(ctx, groupID, previous))
}

func (s *Session) validateSelectionLocked(groupID, nodeID string) error {
	if len(s.config.Groups) == 0 {
		if groupID != "proxy" {
			return errors.New("分组不存在")
		}
		for _, n := range s.config.Nodes {
			if n.ID == nodeID {
				return nil
			}
		}
		return errors.New("节点不存在")
	}
	for _, g := range s.config.Groups {
		if g.ID != groupID {
			continue
		}
		if g.Type != "select" {
			return errors.New("自动测速分组不支持手动切换节点")
		}
		for _, m := range g.Members {
			if m == nodeID {
				return nil
			}
		}
		return errors.New("节点不在该分组中")
	}
	return errors.New("分组不存在")
}

func desiredSelections(cfg spec.RunSpec, selected map[string]string) map[string]string {
	out := map[string]string{}
	if len(cfg.Groups) == 0 {
		if len(cfg.Nodes) == 0 {
			return out
		}
		target := selected["proxy"]
		if !slices.ContainsFunc(cfg.Nodes, func(n spec.Node) bool { return n.ID == target }) {
			target = cfg.Nodes[0].ID
		}
		out["proxy"] = target
		return out
	}
	for _, g := range cfg.Groups {
		if g.Type != "select" || len(g.Members) == 0 {
			continue
		}
		target := selected[g.ID]
		if !slices.Contains(g.Members, target) {
			target = g.Members[0]
		}
		out[g.ID] = target
	}
	return out
}

func (c *Core) Snapshot(ctx context.Context) (ipc.Traffic, error) {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	return c.session.remote.Snapshot(ctx)
}
