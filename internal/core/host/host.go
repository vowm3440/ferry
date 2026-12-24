package host

import (
	"context"
	"crypto/rand"
	"ferry/internal/core/rulesets"
	"ferry/internal/release"
	"ferry/internal/spec"
	"sync"
	"time"
)

type Host struct {
	mu            sync.RWMutex
	operation     chan struct{}
	current       *instance
	subscriptions *subscriptionLifetime
	state         State
	traffic       Traffic
	sampledAt     time.Time
	rateUpload    int64
	rateDownload  int64
	totalUpload   int64
	totalDownload int64
	logs          *logBuffer
	ruleCache     *compiledTestRuleCache
	headlessCache *compiledTestRuleCache
	testPlans     testPlanCache
	ruleSets      *rulesets.Manager
	cachePath     string
	serviceMode   bool
	hasIPv6       func() bool
	resolveOMHY   func(spec.XrayBridgeConfig) (spec.XrayBridgeConfig, bool)
	flushDNS      func()
	connCacheAt   time.Time
	connCache     *rawConnectionsPayload
	connCacheGen  uint64
	connFlight    *connectionFlight
	startCount    int
	reservedStart string
	runningClaim  string
}

type userError string

func (e userError) Error() string       { return string(e) }
func (e userError) UserMessage() string { return string(e) }

var errCanceled = userError("操作已取消或超时")
var errStopped = userError("内核尚未运行")

func New() *Host {
	return &Host{
		operation:     make(chan struct{}, 1),
		state:         State{Status: "stopped", Mode: "rule", Version: release.Version, CoreVersion: release.CoreVersion()},
		logs:          newLogBuffer(),
		ruleCache:     newCompiledTestRuleCache(maxCompiledTestRules),
		headlessCache: newCompiledTestRuleCache(64),
		flushDNS:      flushDNSResolverCache,
	}
}

func NewService(ruleSetsDir string) *Host {
	h := NewWithRuleSets(ruleSetsDir)
	h.serviceMode = true
	h.state.ServiceMode = true
	return h
}

// A timed-out caller can leave while cleanup continues under the operation lock.
// Subsequent operations cannot overtake that cleanup or touch a half-closed box.
func (h *Host) operate(ctx context.Context, action func() error) error {
	if ctx.Err() != nil {
		return errCanceled
	}
	select {
	case h.operation <- struct{}{}:
	case <-ctx.Done():
		return errCanceled
	}
	result := make(chan error, 1)
	go func() { defer func() { <-h.operation }(); result <- action() }()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return errCanceled
	}
}

func (h *Host) Status() State {
	h.mu.RLock()
	defer h.mu.RUnlock()
	state := h.state
	if h.current != nil {
		state.UptimeMs = time.Since(h.current.started).Milliseconds()
	}
	return state
}

func (h *Host) Start(ctx context.Context, s spec.RunSpec) error {
	return h.operate(ctx, func() error { return h.start(ctx, s) })
}

func (h *Host) StartInstance(ctx context.Context, s spec.RunSpec) (string, error) {
	return h.startInstance(ctx, s, "")
}

// The caller learns its one-use claim before it sends a mutating start.
func (h *Host) ReserveStart(ctx context.Context) (string, error) {
	var claim string
	err := h.operate(ctx, func() error {
		if h.Status().Status != "running" {
			claim = rand.Text()
			h.reservedStart = claim
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return claim, nil
}

func (h *Host) StartReserved(ctx context.Context, s spec.RunSpec, claim string) (string, error) {
	if claim == "" {
		return "", userError("服务启动凭据无效")
	}
	return h.startInstance(ctx, s, claim)
}

func (h *Host) startInstance(ctx context.Context, s spec.RunSpec, claim string) (string, error) {
	var id string
	err := h.operate(ctx, func() error {
		if claim != "" {
			if h.reservedStart != claim || h.Status().Status == "running" {
				return nil
			}
			h.reservedStart = ""
		}
		if err := h.start(ctx, s); err != nil {
			return err
		}
		id = h.Status().CoreInstanceID
		if claim != "" {
			h.runningClaim = claim
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

// Invalidate a queued start, or stop precisely the instance it created.
func (h *Host) CancelStart(ctx context.Context, claim string) error {
	return h.operate(ctx, func() error {
		if claim == "" {
			return userError("服务启动凭据无效")
		}
		if h.reservedStart == claim {
			h.reservedStart = ""
		}
		if h.runningClaim == claim {
			return h.stop(ctx)
		}
		return nil
	})
}

// StopInstance compares and stops under the same operation lock used by Start.
// A lost reply can be retried after the matching instance has already stopped.
func (h *Host) StopInstance(ctx context.Context, expected string) error {
	return h.operate(ctx, func() error {
		st := h.Status()
		if expected == "" || (st.Status != "stopped" && st.CoreInstanceID != expected) {
			return userError("服务内核实例已变更，请重新确认运行状态")
		}
		if st.Status == "stopped" {
			return nil
		}
		return h.stop(ctx)
	})
}

func (h *Host) Stop(ctx context.Context) error {
	return h.operate(ctx, func() error { return h.stop(ctx) })
}
