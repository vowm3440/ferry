package app

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ferry/internal/ipc"
	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"ferry/internal/telemetry"
)

type PruneResult struct {
	Removed int `json:"removed"`
	Skipped int `json:"skipped"`
}

// LatencyTestWithMode supports "http" (Clash API 204 probe through running core)
// and "tcp" (direct concurrent TCP handshake RTT, usable even while core is stopped).
func (c *Core) LatencyTestWithMode(ctx context.Context, ids []string, mode string) (map[string]int, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" || mode == "http" {
		return c.LatencyTest(ctx, ids)
	}
	if mode != "tcp" {
		return nil, errors.New("测速模式仅支持 http 或 tcp")
	}
	targets, testable, skipped, err := c.resolveTCPTargets(ids)
	if err != nil {
		return nil, err
	}
	if len(testable) == 0 && skipped > 0 {
		return nil, errors.New("所选节点为纯 UDP（Hysteria2/oh-my-hysteria/TUIC/WireGuard）或链式代理节点，不支持 TCP 握手测速，请启动内核后使用 HTTP 测速")
	}
	c.session.markTesting(testable)
	result := probeTCPTargets(ctx, testable, targets)
	c.session.markLatencyWithSource(testable, result, "tcp")
	if ctx.Err() != nil {
		return result, errors.New("测速已取消")
	}
	return result, nil
}

func bridgeDisabled(cfg spec.RunSpec, node spec.Node, bundledOMHY func() bool) bool {
	info, err := policy.OutboundDisplay(node.Outbound)
	return err != nil || !bridgeEnabledWith(cfg, info.Bridge, bundledOMHY)
}

func httpProbeNodes(cfg spec.RunSpec, ids []string, bundledOMHY func() bool) ([]string, error) {
	if len(ids) == 0 || len(ids) > 1024 {
		return nil, errors.New("请选择需要测速的节点")
	}
	byID := make(map[string]spec.Node, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		byID[node.ID] = node
	}
	testable := make([]string, 0, len(ids))
	for _, id := range ids {
		node, ok := byID[id]
		if !ok {
			return nil, errors.New("测速节点不存在")
		}
		if !bridgeDisabled(cfg, node, bundledOMHY) {
			testable = append(testable, id)
		}
	}
	if len(testable) == 0 {
		return nil, errors.New("请先启用所选节点需要的辅核，再进行 HTTP 测速")
	}
	return testable, nil
}

func isTCPIncompatibleNode(node spec.Node) (string, bool) {
	ep, err := policy.OutboundDisplay(node.Outbound)
	if err != nil || node.Detour != "" || ep.Detour != "" {
		return "", true
	}
	switch strings.ToLower(ep.Type) {
	case "hysteria2", "oh-my-hysteria", "tuic", "wireguard":
		return "", true
	}
	if ep.Server == "" || ep.Port == 0 {
		return "", true
	}
	return net.JoinHostPort(ep.Server, strconv.Itoa(int(ep.Port))), false
}

func (c *Core) resolveTCPTargets(ids []string) (map[string]string, []string, int, error) {
	if len(ids) == 0 || len(ids) > 1024 {
		return nil, nil, 0, errors.New("请选择需要测速的节点")
	}
	c.session.mu.Lock()
	defer c.session.mu.Unlock()
	byID := make(map[string]spec.Node, len(c.session.config.Nodes))
	for _, n := range c.session.config.Nodes {
		byID[n.ID] = n
	}
	targets := make(map[string]string, len(ids))
	testable := make([]string, 0, len(ids))
	skipped := 0
	for _, id := range ids {
		node, ok := byID[id]
		if !ok {
			return nil, nil, 0, errors.New("测速节点不存在")
		}
		addr, skip := isTCPIncompatibleNode(node)
		if skip {
			skipped++
			continue
		}
		targets[id] = addr
		testable = append(testable, id)
	}
	return targets, testable, skipped, nil
}

func probeTCPTargets(ctx context.Context, ids []string, targets map[string]string) map[string]int {
	result := make(map[string]int, len(ids))
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	for _, id := range ids {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			wg.Wait()
			return result
		}
		wg.Add(1)
		go func(nodeID string) {
			defer wg.Done()
			defer func() { <-slots }()
			delay := measureTCPDial(ctx, dialer, targets[nodeID])
			mu.Lock()
			result[nodeID] = delay
			mu.Unlock()
		}(id)
	}
	wg.Wait()
	return result
}

func measureTCPDial(ctx context.Context, dialer *net.Dialer, addr string) int {
	if addr == "" {
		return -1
	}
	started := time.Now()
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return -1
	}
	_ = conn.Close()
	return max(1, int(time.Since(started).Milliseconds()))
}

// PruneTimedOut removes nodes whose latest latency status is "timeout",
// skipping any node still referenced by rules, extra inbounds, or detour chains.
func (n *Nodes) PruneTimedOut(ctx context.Context) (PruneResult, error) {
	timedOut := n.timedOutNodeIDs()
	if len(timedOut) == 0 {
		return PruneResult{}, nil
	}
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.declaredSnapshot()
	protected := protectedNodeRefs(next.Config)
	// A stale timeout may have come from an inert block placeholder.
	bundledOMHY := n.session.omhyReadyFunc()
	for _, node := range next.Config.Nodes {
		if bridgeDisabled(next.Config, node, bundledOMHY) {
			protected[node.ID] = true
		}
	}
	removed, skipped := 0, 0
	for _, id := range timedOut {
		if protected[id] || !slices.ContainsFunc(next.Config.Nodes, func(node spec.Node) bool { return node.ID == id }) {
			if protected[id] {
				skipped++
			}
			continue
		}
		next.Config.Nodes = slices.DeleteFunc(slices.Clone(next.Config.Nodes), func(node spec.Node) bool { return node.ID == id })
		detachNodeReferences(&next, id)
		removed++
	}
	if removed == 0 {
		return PruneResult{Removed: 0, Skipped: skipped}, nil
	}
	syncDynamicGroups(&next)
	next.Selected = filterValidSelections(next.Config, next.Selected)
	if err := n.session.reconfigureDeclared(ctx, next); err != nil {
		return PruneResult{}, err
	}
	return PruneResult{Removed: removed, Skipped: skipped}, nil
}

func (n *Nodes) timedOutNodeIDs() []string {
	n.session.inspection.mu.Lock()
	defer n.session.inspection.mu.Unlock()
	var out []string
	for id, val := range n.session.inspection.latencies {
		if val.Status == "timeout" && val.Source != "tcp" {
			out = append(out, id)
		}
	}
	return out
}

func protectedNodeRefs(cfg spec.RunSpec) map[string]bool {
	protected := map[string]bool{}
	for _, node := range cfg.Nodes {
		if d, _ := node.EffectiveDetour(); d != "" {
			protected[d] = true
		}
	}
	for _, r := range cfg.Rules {
		if r.TargetID != "" && r.TargetID != "proxy" {
			protected[r.TargetID] = true
		}
	}
	for _, b := range cfg.Inbound.ExtraInbounds {
		if b.Target != "" && b.Target != "direct" && b.Target != "block" && b.Target != "proxy" {
			protected[b.Target] = true
		}
	}
	return protected
}

// InspectExit probes a node's real egress IP, country, ASN, and ISP via the core.
func (n *Nodes) InspectExit(ctx context.Context, nodeID string) (telemetry.ExitInfo, error) {
	nodeID = strings.TrimSpace(nodeID)
	n.session.mu.Lock()
	node, missing := n.session.nodeBridgeStatus(n.session.config, nodeID)
	inspector, ok := n.session.remote.(ipc.ExitInspector)
	n.session.mu.Unlock()
	if node.ID == "" {
		return telemetry.ExitInfo{}, errors.New("节点不存在")
	}
	if missing != "" {
		return telemetry.ExitInfo{}, bridgeRequiredError(missing)
	}
	if !ok {
		return telemetry.ExitInfo{}, errors.New("当前内核不支持出口体检")
	}
	return inspector.InspectExit(ctx, nodeID)
}
