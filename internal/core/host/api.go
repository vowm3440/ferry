package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

func (h *Host) SetMode(ctx context.Context, mode string) error {
	if mode != "rule" && mode != "global" && mode != "direct" {
		return userError("代理模式无效")
	}
	return h.operate(ctx, func() error {
		running := h.active()
		if running == nil {
			return errStopped
		}
		h.mu.RLock()
		previous := h.state.Mode
		h.mu.RUnlock()
		if previous != mode {
			h.suspendSubscriptions()
		}
		if err := running.request(ctx, http.MethodPatch, "/configs", map[string]string{"mode": mode}, nil); err != nil {
			h.suspendSubscriptions()
			h.reconcileRunningMode(running)
			return err
		}
		h.applyRunningMode(running, mode)
		return nil
	})
}

func (h *Host) reconcileRunningMode(running *instance) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var config struct {
		Mode string `json:"mode"`
	}
	if running.request(ctx, http.MethodGet, "/configs", nil, &config) != nil {
		return
	}
	switch config.Mode {
	case "rule", "global", "direct":
		h.applyRunningMode(running, config.Mode)
	}
}

func (h *Host) applyRunningMode(running *instance, mode string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.state.Mode = mode
	h.enableSubscriptionsLocked()
	if h.ruleSets != nil {
		h.ruleSets.SetLocalProxyPort(0)
		if mode == "direct" {
			h.ruleSets.SetProxyDialer(nil)
		} else {
			h.ruleSets.SetProxyDialer(safeRuleSetProxyDialer(running))
		}
	}
}

func (h *Host) SelectNode(ctx context.Context, groupID, nodeID string) error {
	return h.operate(ctx, func() error {
		running := h.active()
		if running == nil {
			return errStopped
		}
		if !running.groups[groupID][nodeID] {
			return userError("节点不属于该手动选择分组")
		}
		wasEnabled := h.suspendSubscriptions()
		err := running.request(ctx, http.MethodPut, "/proxies/"+url.PathEscape(groupID), map[string]string{"name": nodeID}, nil)
		if wasEnabled {
			h.mu.Lock()
			h.enableSubscriptionsLocked()
			h.mu.Unlock()
		}
		return err
	})
}

func (h *Host) active() *instance {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.current
}

func (i *instance) request(ctx context.Context, method, path string, input, output any) error {
	return i.requestWith(i.client, ctx, method, path, input, output)
}

// requestWith lets a caller that legitimately waits longer than the default
// control timeout (latency probes) bring its own client.
func (i *instance) requestWith(client *http.Client, ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return errors.New("内核控制参数无效")
		}
		body = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, "http://"+i.address+path, body)
	if err != nil {
		return errors.New("无法创建内核控制请求")
	}
	request.Header.Set("Authorization", "Bearer "+i.secret)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return errors.New("内核控制请求失败或超时")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return errors.New("内核拒绝控制请求")
	}
	if output == nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (4<<20)+1))
	if err != nil || len(data) > 4<<20 || json.Unmarshal(data, output) != nil {
		return errors.New("内核返回的数据无效或超过限制")
	}
	return nil
}
