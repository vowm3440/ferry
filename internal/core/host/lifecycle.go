package host

import (
	"context"
	"crypto/rand"
	"ferry/internal/core/compile"
	"ferry/internal/core/xraybridge"
	"ferry/internal/memctl"
	"ferry/internal/spec"
	"time"
)

func (h *Host) start(ctx context.Context, s spec.RunSpec) error {
	if ctx.Err() != nil {
		return errCanceled
	}
	h.mu.Lock()
	if h.current != nil {
		h.mu.Unlock()
		return nil
	}
	h.state.Status, h.state.Error = "starting", ""
	h.mu.Unlock()
	if s.Inbound.Tun.Enabled && !h.serviceMode {
		return h.fail(userError("用户态内核不支持 TUN，请安装并启用系统服务"))
	}
	effective := h.effectiveSpec(s)
	options, bridge, err := h.prepareOptions(ctx, effective)
	if err != nil {
		return h.fail(err)
	}
	if !hasClashAPI {
		_ = bridge.Close()
		return h.fail(userError("当前内核构建未启用 Clash API"))
	}
	running, err := newInstance(options, effective, h.logs, h.cachePath)
	if err != nil {
		_ = bridge.Close()
		if s.Inbound.Tun.Enabled {
			return h.fail(userError("TUN 启动失败，请检查网络适配器冲突或系统服务权限，可退回系统代理模式"))
		}
		return h.fail(err)
	}
	running.bridge = bridge
	if ctx.Err() != nil {
		if err := running.close(); err != nil {
			return h.fail(err)
		}
		return h.fail(errCanceled)
	}
	h.attachRunning(running, s)
	memctl.ReclaimAsync()
	return nil
}

func (h *Host) prepareOptions(ctx context.Context, effective spec.RunSpec) (instanceConfig, *xraybridge.Process, error) {
	bridge, endpoints, err := xraybridge.Start(ctx, effective.XrayBridge, effective.Nodes, h.serviceMode)
	if err != nil {
		return instanceConfig{}, nil, userError(err.Error())
	}
	var compileBridges map[string]compile.BridgeEndpoint
	if len(endpoints) > 0 {
		compileBridges = make(map[string]compile.BridgeEndpoint, len(endpoints))
		for id, ep := range endpoints {
			compileBridges[id] = compile.BridgeEndpoint{Port: ep.Port, Username: ep.Username, Password: ep.Password}
		}
	}
	options, meta, err := compile.CompileWithRuleMeta(effective, compileBridges)
	if err != nil {
		_ = bridge.Close()
		return instanceConfig{}, nil, userError(err.Error())
	}
	if err := h.loadRuleSets(effective, &options); err != nil {
		_ = bridge.Close()
		return instanceConfig{}, nil, err
	}
	return instanceConfig{options: options, ruleMeta: meta}, bridge, nil
}

func (h *Host) attachRunning(running *instance, s spec.RunSpec) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.current, h.sampledAt = running, running.started
	h.reservedStart, h.runningClaim = "", ""
	h.rateUpload, h.rateDownload = 0, 0
	h.totalUpload, h.totalDownload = 0, 0
	h.traffic = Traffic{}
	h.connCache = nil
	h.connCacheAt = time.Time{}
	h.state.CoreInstanceID = rand.Text()
	h.startCount++
	if h.startCount > 1 {
		h.state.RestartCount = h.startCount - 1
	}
	h.state.Status, h.state.Mode, h.state.Error = "running", s.Mode, ""
	h.state.TunEnabled = s.Inbound.Tun.Enabled
	h.state.MixedPort = s.Inbound.MixedPort
	h.enableSubscriptionsLocked()
	if h.ruleSets != nil {
		h.ruleSets.SetLocalProxyPort(0)
		if s.Mode == "direct" {
			h.ruleSets.SetProxyDialer(nil)
		} else {
			h.ruleSets.SetProxyDialer(safeRuleSetProxyDialer(running))
		}
	}
}

func (h *Host) stop() error {
	h.suspendSubscriptions()
	h.mu.RLock()
	running := h.current
	h.mu.RUnlock()
	if running != nil {
		if err := running.close(); err != nil {
			h.detach()
			return h.fail(err)
		}
	}
	h.detach()
	h.mu.Lock()
	h.state.Status, h.state.Error = "stopped", ""
	h.mu.Unlock()
	memctl.ReclaimAsync()
	return nil
}

func (h *Host) detach() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.current = nil
	h.reservedStart, h.runningClaim = "", ""
	h.state.CoreInstanceID = ""
	h.state.TunEnabled = false
	h.state.MixedPort = 0
	h.sampledAt = time.Time{}
	h.rateUpload, h.rateDownload = 0, 0
	h.totalUpload, h.totalDownload = 0, 0
	h.state.UptimeMs, h.state.MemoryBytes = 0, 0
	h.traffic = zeroTraffic()
	h.connCache = nil
	h.connCacheAt = time.Time{}
	if h.ruleSets != nil {
		h.ruleSets.SetLocalProxyPort(0)
		h.ruleSets.SetProxyDialer(nil)
	}
}

func (h *Host) fail(err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Status, h.state.Error = "error", err.Error()
	return err
}
