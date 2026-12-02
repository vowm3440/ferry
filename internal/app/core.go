package app

import (
	"context"
	"errors"
	"slices"

	"ferry/internal/ipc"
	"ferry/internal/spec"
)

type Core struct{ session *Session }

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
	if err := c.session.requireStopped(ctx, "请先停止内核，再导入配置"); err != nil {
		return err
	}
	next := c.session.snapshot()
	next.Config = config
	next.Settings = fromSpec(next.Settings, config)
	next.Subs = []savedSubscription{} // a developer configuration replaces imported nodes.
	next.Selected = map[string]string{}
	next.Favorites = map[string]bool{}
	return c.session.commit(next)
}

func (c *Core) Start(ctx context.Context) error {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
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
	if c.session.state(ctx).Status == "running" {
		return nil
	}
	if len(c.session.config.Nodes) == 0 {
		return errors.New("请先在「订阅」页导入节点")
	}
	if err := c.session.startConfig(ctx, c.session.config); err != nil {
		return err
	}
	c.session.applyValidSelectionsLocked(ctx)
	return nil
}

func (c *Core) Stop(ctx context.Context) error {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	c.session.recovery.desired = false
	c.session.recovery.proxyWanted = false
	err := c.session.remote.Stop(ctx)
	if c.session.proxy != nil {
		err = errors.Join(err, c.session.proxy.Disable())
	}
	return err
}

func (c *Core) Restart(ctx context.Context) error {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	if err := c.session.remote.Stop(ctx); err != nil {
		return err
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

func (c *Core) SetMode(ctx context.Context, mode string) error {
	if mode != "rule" && mode != "global" && mode != "direct" {
		return errors.New("代理模式无效")
	}
	c.session.mu.Lock()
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
	c.session.mu.Lock()
	if err := c.session.validateSelectionLocked(groupID, nodeID); err != nil {
		c.session.mu.Unlock()
		return err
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
		if err := c.session.remote.SelectNode(ctx, groupID, nodeID); err != nil {
			c.session.mu.Unlock()
			return err
		}
	}
	next := c.session.snapshot()
	if next.Selected == nil {
		next.Selected = map[string]string{}
	}
	next.Selected[groupID] = nodeID
	if err := c.session.commit(next); err != nil {
		if running {
			if prev := c.session.selected[groupID]; prev != "" {
				_ = c.session.remote.SelectNode(ctx, groupID, prev)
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

func (s *Session) applyValidSelectionsLocked(ctx context.Context) {
	cleaned := map[string]string{}
	for groupID, nodeID := range desiredSelections(s.config, s.selected) {
		if s.remote.SelectNode(ctx, groupID, nodeID) == nil {
			if prev, ok := s.selected[groupID]; ok && prev == nodeID {
				cleaned[groupID] = nodeID
			}
		}
	}
	s.selected = cleaned
}

func (c *Core) Snapshot(ctx context.Context) (ipc.Traffic, error) {
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	return c.session.remote.Snapshot(ctx)
}
