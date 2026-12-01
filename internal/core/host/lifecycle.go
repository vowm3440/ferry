package host

import (
	"context"
	"ferry/internal/core/compile"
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
	options, err := compile.Compile(effective)
	if err != nil {
		return h.fail(userError(err.Error()))
	}
	if err := h.loadRuleSets(effective, &options); err != nil {
		return h.fail(err)
	}
	if !hasClashAPI {
		return h.fail(userError("当前内核构建未启用 Clash API"))
	}
	running, err := newInstance(options, effective, h.logs, h.cachePath)
	if err != nil {
		if s.Inbound.Tun.Enabled {
			return h.fail(userError("TUN 启动失败，请检查网络适配器冲突或系统服务权限，可退回系统代理模式"))
		}
		return h.fail(err)
	}
	if ctx.Err() != nil {
		if err := running.close(); err != nil {
			return h.fail(err)
		}
		return h.fail(errCanceled)
	}
	h.attachRunning(running, s)
	return nil
}

func (h *Host) attachRunning(running *instance, s spec.RunSpec) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.current, h.sampledAt = running, running.started
	h.rateUpload, h.rateDownload = 0, 0
	h.totalUpload, h.totalDownload = 0, 0
	h.traffic = zeroTraffic()
	h.connCache = nil
	h.connCacheAt = time.Time{}
	h.startCount++
	if h.startCount > 1 {
		h.state.RestartCount = h.startCount - 1
	}
	h.state.Status, h.state.Mode, h.state.Error = "running", s.Mode, ""
	if h.ruleSets != nil {
		h.ruleSets.SetLocalProxyPort(s.Inbound.MixedPort)
	}
}

func (h *Host) stop() error {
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
	return nil
}

func (h *Host) detach() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.current = nil
	h.sampledAt = time.Time{}
	h.rateUpload, h.rateDownload = 0, 0
	h.totalUpload, h.totalDownload = 0, 0
	h.state.UptimeMs, h.state.MemoryBytes = 0, 0
	h.traffic = zeroTraffic()
	h.connCache = nil
	h.connCacheAt = time.Time{}
	if h.ruleSets != nil {
		h.ruleSets.SetLocalProxyPort(0)
	}
}

func (h *Host) fail(err error) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Status, h.state.Error = "error", err.Error()
	return err
}
