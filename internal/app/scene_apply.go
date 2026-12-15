package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"strconv"
	"time"

	"ferry/internal/ipc"
	"ferry/internal/spec"
)

type sceneChange struct {
	s                                                   *Session
	next                                                savedSession
	state                                               ipc.State
	previousConfig                                      spec.RunSpec
	previousSelections                                  map[string]string
	group, node, mode                                   string
	proxyMode                                           string
	proxyBefore, proxyAfter                             int
	save, reload                                        bool
	triedRestart, triedMode, triedSelection, triedProxy bool
}

// The caller holds session.mu. Keep disk and memory at their original state
// until all live changes, including WinINet, have acknowledged success.
func (s *Session) applySceneLocked(ctx context.Context, scene NetworkScene) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	c := &sceneChange{s: s, next: s.snapshot(), node: scene.PrimaryOutbound, proxyMode: scene.ProxyMode}
	c.reload = applySceneConfigToggles(&c.next, scene)
	c.save = c.reload
	if c.node != "" {
		group, ok := findSelectGroupInSpec(c.next.Config, c.node)
		if !ok {
			return false, errors.New("场景的首选出站当前不可用")
		}
		c.group = group
		c.save = c.save || c.next.Selected[group] != c.node || c.next.Declarations.Selected[group] != ""
		c.next.Selected[group] = c.node
		delete(c.next.Declarations.Selected, group)
	}
	if c.proxyMode == "" && c.group == "" && !c.reload {
		return false, nil
	}
	if err := c.prepare(ctx); err != nil {
		return false, err
	}
	if err := c.apply(ctx); err != nil {
		return false, c.rollback(err)
	}
	if c.proxyMode != "" {
		s.recovery.proxyWanted = c.proxyAfter != 0
	}
	return c.triedRestart, nil
}

func (c *sceneChange) prepare(ctx context.Context) error {
	state, err := c.s.remote.Status(ctx)
	if err != nil || (state.Status != "running" && state.Status != "stopped") {
		return errors.New("无法确认可切换的内核状态")
	}
	c.state = state
	c.previousConfig = c.s.config
	if state.Status == "running" {
		switch state.Mode {
		case "direct", "rule", "global":
			c.previousConfig.Mode = state.Mode
		default:
			return errors.New("无法确认运行中的代理模式")
		}
		if state.TunEnabled != nil {
			c.previousConfig.Inbound.Tun.Enabled = *state.TunEnabled
		}
	}
	c.prepareMode()
	if err := c.prepareProxy(); err != nil {
		return err
	}
	if state.Status == "running" && (c.reload || c.group != "") {
		return c.captureSelections(ctx)
	}
	return nil
}

func (c *sceneChange) prepareMode() {
	switch c.proxyMode {
	case "system", "tun":
		c.mode = "rule"
		tun := c.proxyMode == "tun"
		c.save = c.save || c.next.Config.Inbound.Tun.Enabled != tun
		c.reload = c.reload || c.previousConfig.Inbound.Tun.Enabled != tun
		c.next.Config.Inbound.Tun.Enabled = tun
	case "direct":
		c.mode = "direct"
	}
	if c.mode != "" {
		c.save = c.save || c.next.Config.Mode != c.mode
		c.next.Config.Mode = c.mode
	}
}

func (c *sceneChange) prepareProxy() error {
	if c.proxyMode == "" {
		return nil
	}
	if c.s.proxy == nil {
		return errors.New("场景需要系统代理控制器")
	}
	if c.proxyMode == "system" {
		if c.state.Status != "running" {
			return errors.New("系统代理场景需要先启动内核")
		}
		c.proxyAfter = int(c.next.Config.Inbound.MixedPort)
	}
	var err error
	c.proxyBefore, err = sceneProxyPort(c.s.proxy)
	return err
}

func sceneProxyPort(ctrl ProxyController) (int, error) {
	on, address, err := ctrl.Status()
	if err != nil || !on {
		return 0, err
	}
	host, port, err := net.SplitHostPort(address)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	if err != nil || parseErr != nil || n == 0 || host != "127.0.0.1" {
		return 0, errors.New("无法确认系统代理地址")
	}
	return int(n), nil
}

func (c *sceneChange) captureSelections(ctx context.Context) error {
	inspector, ok := c.s.remote.(ipc.SelectionInspector)
	if !ok {
		return errors.New("当前内核无法读取运行中的节点选择")
	}
	selected, err := inspector.CurrentSelections(ctx)
	if err != nil {
		return err
	}
	if !c.reload && selected[c.group] == "" {
		return errors.New("无法确认运行中的首选节点")
	}
	if c.reload && !maps.Equal(selected, desiredSelections(c.previousConfig, selected)) {
		return errors.New("运行中的节点选择与当前配置不一致")
	}
	c.previousSelections = maps.Clone(selected)
	return nil
}

func (c *sceneChange) apply(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.state.Status == "running" {
		if err := c.applyLive(ctx); err != nil {
			return err
		}
	}
	if c.proxyBefore != c.proxyAfter {
		c.triedProxy = true
		if err := c.setProxy(c.proxyAfter); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.save {
		return c.s.commit(c.next)
	}
	return nil
}

func (c *sceneChange) applyLive(ctx context.Context) error {
	if c.reload {
		c.triedRestart = true
		cfg := c.next.Config
		if c.mode == "" {
			cfg.Mode = c.previousConfig.Mode
		}
		if c.proxyMode != "system" && c.proxyMode != "tun" {
			cfg.Inbound.Tun.Enabled = c.previousConfig.Inbound.Tun.Enabled
		}
		selected := maps.Clone(c.previousSelections)
		if c.group != "" {
			selected[c.group] = c.node
		}
		return c.restart(ctx, cfg, selected, c.state.ServiceMode || cfg.Inbound.Tun.Enabled)
	}
	if c.mode != "" && c.mode != c.previousConfig.Mode {
		c.triedMode = true
		if err := c.s.remote.SetMode(ctx, c.mode); err != nil {
			return err
		}
	}
	if c.group != "" && c.node != c.previousSelections[c.group] {
		c.triedSelection = true
		if err := c.s.remote.SelectNode(ctx, c.group, c.node); err != nil {
			return err
		}
	}
	return c.verifyHot(ctx, c.mode, c.node)
}

func (c *sceneChange) restart(ctx context.Context, cfg spec.RunSpec, selected map[string]string, service bool) error {
	if err := c.s.remote.Stop(ctx); err != nil {
		return err
	}
	start := c.s.remote.Start
	if router, ok := c.s.remote.(interface {
		StartInMode(context.Context, json.RawMessage, bool) error
	}); ok {
		start = func(ctx context.Context, raw json.RawMessage) error { return router.StartInMode(ctx, raw, service) }
	}
	if err := sendStartupConfig(ctx, startupConfig(cfg), start); err != nil {
		return err
	}
	if err := c.s.restoreSelections(ctx, cfg, selected); err != nil {
		return err
	}
	state, err := c.s.remote.Status(ctx)
	if err != nil || state.Status != "running" || state.Mode != cfg.Mode || (state.TunEnabled != nil && *state.TunEnabled != cfg.Inbound.Tun.Enabled) {
		return errors.New("无法确认场景配置已在内核运行")
	}
	live, err := c.s.remote.(ipc.SelectionInspector).CurrentSelections(ctx)
	if err != nil || !maps.Equal(live, selected) {
		return errors.New("无法确认场景的运行中节点选择")
	}
	return nil
}

func (c *sceneChange) setProxy(port int) error {
	var err error
	if port == 0 {
		err = c.s.proxy.Disable()
	} else {
		err = c.s.proxy.Enable(port)
	}
	if err != nil {
		return err
	}
	actual, err := sceneProxyPort(c.s.proxy)
	if err != nil || actual != port {
		return errors.New("无法确认系统代理已切换")
	}
	return nil
}

func (c *sceneChange) verifyHot(ctx context.Context, mode, node string) error {
	if c.triedMode {
		state, err := c.s.remote.Status(ctx)
		if err != nil || state.Status != "running" || state.Mode != mode {
			return errors.New("无法确认场景的运行中代理模式")
		}
	}
	if c.triedSelection {
		live, err := c.s.remote.(ipc.SelectionInspector).CurrentSelections(ctx)
		if err != nil || live[c.group] != node {
			return errors.New("无法确认场景的运行中节点选择")
		}
	}
	return nil
}

func (c *sceneChange) rollback(cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var rollback error
	if c.triedProxy {
		rollback = c.setProxy(c.proxyBefore)
	}
	if c.triedRestart {
		rollback = errors.Join(rollback, c.restart(ctx, c.previousConfig, c.previousSelections, c.state.ServiceMode))
	}
	if c.triedSelection {
		rollback = errors.Join(rollback, c.s.remote.SelectNode(ctx, c.group, c.previousSelections[c.group]))
	}
	if c.triedMode {
		rollback = errors.Join(rollback, c.s.remote.SetMode(ctx, c.previousConfig.Mode))
	}
	if rollback == nil {
		rollback = c.verifyHot(ctx, c.previousConfig.Mode, c.previousSelections[c.group])
	}
	if rollback != nil {
		return errors.Join(cause, errors.New("场景回退失败，请检查内核和系统代理状态"), rollback)
	}
	return cause
}
