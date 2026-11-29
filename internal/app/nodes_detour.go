package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"ferry/internal/spec"
)

// SetDetour assigns or clears a node's upstream pre-proxy (detour).
func (n *Nodes) SetDetour(ctx context.Context, nodeID, detourID string) error {
	nodeID = strings.TrimSpace(nodeID)
	detourID = strings.TrimSpace(detourID)
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.snapshot()
	nodes := slices.Clone(next.Config.Nodes)
	idx := slices.IndexFunc(nodes, func(item spec.Node) bool { return item.ID == nodeID })
	if idx < 0 {
		return errors.New("节点不存在")
	}
	cleanOutbound, err := stripOutboundDetour(nodes[idx].Outbound)
	if err != nil {
		return errors.New("节点配置无效")
	}
	nodes[idx].Detour = detourID
	nodes[idx].Outbound = cleanOutbound
	next.Config.Nodes = nodes
	if err := next.Config.Validate(); err != nil {
		return err
	}
	if err := validateImportedConfig(next.Config); err != nil {
		return err
	}
	return n.session.reconfigure(ctx, next)
}

func stripOutboundDetour(raw json.RawMessage) (json.RawMessage, error) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	if _, exists := obj["detour"]; !exists {
		return raw, nil
	}
	delete(obj, "detour")
	return json.Marshal(obj)
}
