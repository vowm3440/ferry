package host

import (
	"context"
	"errors"
	"time"
)

var errSubscriptionChanged = errors.New("内核实例或代理模式已变更，请重新下载订阅")

// All fields except the context itself are protected by Host.mu. Shutdown
// first closes admission, then cancels and drains the previous generation.
type subscriptionLifetime struct {
	ctx     context.Context
	cancel  context.CancelFunc
	busy    int
	drained chan struct{}
}

func (h *Host) enableSubscriptionsLocked() {
	if h.subscriptions != nil || h.current == nil || h.state.Mode == "direct" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	h.subscriptions = &subscriptionLifetime{ctx: ctx, cancel: cancel, drained: make(chan struct{})}
}

func (h *Host) suspendSubscriptions() bool {
	h.mu.Lock()
	l := h.subscriptions
	if l == nil {
		h.mu.Unlock()
		return false
	}
	h.subscriptions = nil
	l.cancel()
	if l.busy == 0 {
		close(l.drained)
	}
	h.mu.Unlock()
	select {
	case <-l.drained:
	case <-time.After(time.Second):
	}
	return true
}

func (h *Host) acquireSubscription() (*instance, *subscriptionLifetime, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	l := h.subscriptions
	if h.current == nil || h.state.Status != "running" || h.state.Mode == "direct" || l == nil {
		return nil, nil, errSubscriptionChanged
	}
	l.busy++
	return h.current, l, nil
}

func (h *Host) releaseSubscription(l *subscriptionLifetime) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	l.busy--
	if h.subscriptions == l {
		return true
	}
	if l.busy == 0 {
		close(l.drained)
	}
	return false
}
