package host

import (
	"context"
	"strings"

	"github.com/sagernet/sing-box/adapter"
)

type outboundSelector interface {
	SelectOutbound(string) bool
}

func (h *Host) SetMode(ctx context.Context, mode string) error {
	if mode != "rule" && mode != "global" && mode != "direct" {
		return userError("\u4ee3\u7406\u6a21\u5f0f\u65e0\u6548")
	}
	return h.operate(ctx, func() error {
		running := h.active()
		if running == nil || running.mode == nil {
			return errStopped
		}
		previous := strings.ToLower(running.mode.Mode())
		if previous != mode {
			h.suspendSubscriptions()
		}
		running.mode.SetMode(mode)
		actual := strings.ToLower(running.mode.Mode())
		if actual != mode {
			reconciled := actual
			if reconciled != "rule" && reconciled != "global" && reconciled != "direct" {
				reconciled = previous
			}
			h.applyRunningMode(running, reconciled)
			return userError("\u4ee3\u7406\u6a21\u5f0f\u4e0d\u53ef\u7528")
		}
		h.applyRunningMode(running, actual)
		return nil
	})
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
			return userError("\u8282\u70b9\u4e0d\u5c5e\u4e8e\u8be5\u624b\u52a8\u9009\u62e9\u5206\u7ec4")
		}
		wasEnabled := h.suspendSubscriptions()
		err := running.selectGroupMember(ctx, groupID, nodeID)
		if wasEnabled {
			h.mu.Lock()
			h.enableSubscriptionsLocked()
			h.mu.Unlock()
		}
		return err
	})
}

func (i *instance) selectGroupMember(ctx context.Context, groupID, member string) error {
	if ctx.Err() != nil || i.box == nil || i.box.Outbound() == nil {
		return errCanceled
	}
	out, ok := i.box.Outbound().Outbound(groupID)
	group, groupOK := out.(adapter.OutboundGroup)
	selector, selectorOK := out.(outboundSelector)
	if !ok || !groupOK || !selectorOK || !containsTag(group.All(), member) || !selector.SelectOutbound(member) {
		return userError("\u65e0\u6cd5\u9009\u62e9\u8be5\u5206\u7ec4\u8282\u70b9")
	}
	return nil
}

func containsTag(tags []string, value string) bool {
	for _, tag := range tags {
		if tag == value {
			return true
		}
	}
	return false
}

func (h *Host) active() *instance {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.current
}
