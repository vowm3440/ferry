package host

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"ferry/internal/core/compile"
	"ferry/internal/core/omhybridge"
	"ferry/internal/core/xraybridge"
	"ferry/internal/memctl"
	"ferry/internal/spec"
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
	options, bridges, err := h.prepareOptions(ctx, effective, bridgeStarters{xray: xraybridge.Start, omhy: omhybridge.Start})
	if err != nil {
		return h.fail(err)
	}
	running, err := newInstance(&options, effective, h.logs, h.cachePath)
	if err != nil {
		if s.Inbound.Tun.Enabled {
			err = userError("TUN 启动失败，请检查网络适配器冲突或系统服务权限，可退回系统代理模式")
		}
		return h.fail(errors.Join(err, bridges.Close()))
	}
	running.auxiliaryBridges = bridges
	if ctx.Err() != nil {
		err = errCanceled
	} else if h.ruleSets != nil {
		err = h.RuleSetSync(ctx, effective.RuleSetDefinitions())
	}
	if err == nil {
		err = bridges.checkRunning()
	}
	if err != nil {
		return h.fail(errors.Join(err, running.close()))
	}
	h.attachRunning(running, effective, startupDigestFor(s, effective, options.startupDigest))
	bridges.watch(h.logs)
	memctl.ReclaimAsync()
	return nil
}

func (h *Host) prepareOptions(ctx context.Context, effective spec.RunSpec, start bridgeStarters) (instanceConfig, *auxiliaryBridges, error) {
	plan, err := compile.Prepare(effective)
	if err != nil {
		return instanceConfig{}, nil, userError(err.Error())
	}
	options, meta, err := plan.Build(ctx, nil, compile.BridgePaths{})
	if err != nil {
		return instanceConfig{}, nil, userError(err.Error())
	}
	needsBridge := len(plan.Xray)+len(plan.OMHY) > 0
	if err := h.loadRuleSets(effective, &options, needsBridge); err != nil {
		return instanceConfig{}, nil, err
	}
	if ctx.Err() != nil {
		return instanceConfig{}, nil, errCanceled
	}
	if !hasClashAPI {
		return instanceConfig{}, nil, userError("当前内核构建未启用 Clash API")
	}
	config := instanceConfig{options: options, ruleMeta: meta, startupDigest: plan.StartupDigest(), nodes: plan.Nodes}
	if !needsBridge {
		return config, nil, nil
	}
	bridges, endpoints, err := start.launch(ctx, effective, plan, h.serviceMode)
	if err == nil {
		// Generated credentials and executable pins are absent from the node JSON.
		for _, ep := range endpoints {
			config.bridgeSecrets = append(config.bridgeSecrets, ep.Username, ep.Password)
		}
		for _, pin := range []string{effective.OMHYBridge.SHA256, effective.XrayBridge.SHA256} {
			config.bridgeSecrets = append(config.bridgeSecrets, pin, strings.ToUpper(pin))
		}
		config.options, config.ruleMeta, err = plan.Build(ctx, endpoints, bridges.imagePaths())
		if err == nil {
			config.options.Route.RuleSet = options.Route.RuleSet
		}
	}
	if err == nil && ctx.Err() != nil {
		err = errCanceled
	}
	if err != nil {
		return instanceConfig{}, nil, userError(errors.Join(err, bridges.Close()).Error())
	}
	return config, bridges, nil
}

func (h *Host) resetRuntimeLocked() {
	h.invalidateConnectionsLocked()
	h.reservedStart, h.runningClaim = "", ""
	h.rateUpload, h.rateDownload = 0, 0
	h.totalUpload, h.totalDownload = 0, 0
	h.state.UptimeMs, h.state.MemoryBytes = 0, 0
	if h.ruleSets != nil {
		h.ruleSets.SetLocalProxyPort(0)
	}
}

func (h *Host) attachRunning(running *instance, s spec.RunSpec, digest string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resetRuntimeLocked()
	h.current, h.sampledAt = running, running.started
	memctl.SetActivitySource(running.traffic)
	h.traffic = Traffic{}
	h.state.CoreInstanceID = rand.Text()
	h.state.StartupDigest = digest
	h.state.LogLevel = s.Log.Level
	h.startCount++
	h.state.RestartCount = h.startCount - 1
	h.state.Status, h.state.Mode, h.state.Error = "running", s.Mode, ""
	h.state.TunEnabled = s.Inbound.Tun.Enabled
	h.state.MixedPort = s.Inbound.MixedPort
	h.enableSubscriptionsLocked()
	if h.ruleSets != nil {
		if s.Mode == "direct" {
			h.ruleSets.SetProxyDialer(nil)
		} else {
			h.ruleSets.SetProxyDialer(safeRuleSetProxyDialer(running))
		}
	}
}

func (h *Host) stop(ctx context.Context) error {
	h.suspendSubscriptions()
	h.mu.RLock()
	running := h.current
	tunEnabled := h.state.TunEnabled
	flushDNS := h.flushDNS
	h.mu.RUnlock()
	var closeConnections, closeCore func() error
	if running != nil && running.traffic != nil {
		closeConnections = func() error { return h.CloseConnection(ctx, "") }
	}
	if running != nil {
		closeCore = running.close
	}
	err := closeRuntime(closeConnections, closeCore, tunEnabled, flushDNS)
	h.detach()
	if err != nil {
		return h.fail(err)
	}
	h.mu.Lock()
	h.state.Status, h.state.Error = "stopped", ""
	h.mu.Unlock()
	memctl.ReclaimAsync()
	return nil
}

func closeRuntime(closeConnections, closeCore func() error, tunEnabled bool, flushDNS func()) error {
	var connectionErr, coreErr error
	if closeConnections != nil {
		connectionErr = closeConnections()
	}
	if closeCore != nil {
		coreErr = closeCore()
	}
	if tunEnabled && coreErr == nil && flushDNS != nil {
		flushDNS()
	}
	return errors.Join(connectionErr, coreErr)
}

func (h *Host) detach() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.resetRuntimeLocked()
	memctl.SetActivitySource(nil)
	h.current = nil
	h.state.CoreInstanceID = ""
	h.state.StartupDigest, h.state.LogLevel = "", ""
	h.state.TunEnabled = false
	h.state.MixedPort = 0
	h.sampledAt = time.Time{}
	h.traffic = zeroTraffic()
	if h.ruleSets != nil {
		h.ruleSets.SetProxyDialer(nil)
	}
}

func (h *Host) fail(err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Status, h.state.Error = "error", err.Error()
	return err
}
