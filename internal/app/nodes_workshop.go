package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode"

	"ferry/internal/spec"
	"ferry/internal/spec/policy"
)

type NodeInput struct {
	ID           string `json:"id"`
	Tag          string `json:"tag"`
	Alias        string `json:"alias,omitempty"`
	Detour       string `json:"detour,omitempty"`
	OutboundJSON string `json:"outboundJson"`
	GroupID      string `json:"groupId,omitempty"`
}

type NodeDetail struct {
	Node         Node   `json:"node"`
	OutboundJSON string `json:"outboundJson"`
}

func (n *Nodes) Get(_ context.Context, id string) (NodeDetail, error) {
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	idx := slices.IndexFunc(n.session.config.Nodes, func(node spec.Node) bool { return node.ID == id })
	if idx < 0 {
		return NodeDetail{}, errors.New("节点不存在")
	}
	node := n.session.config.Nodes[idx]
	var pretty bytes.Buffer
	if json.Indent(&pretty, node.Outbound, "", "  ") != nil {
		pretty.Write(node.Outbound)
	}
	view, err := n.buildNodeView(node, nil, n.detourLabelMap())
	if err != nil {
		return NodeDetail{}, err
	}
	return NodeDetail{Node: view, OutboundJSON: pretty.String()}, nil
}

func (n *Nodes) SaveNode(ctx context.Context, input NodeInput) (Node, error) {
	specNode, isNew, err := buildWorkshopNode(input)
	if err != nil {
		return Node{}, err
	}
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.snapshot()
	next.Config.Nodes = upsertSpecNode(next.Config.Nodes, specNode, isNew)
	if len(next.Config.Nodes) > spec.MaxNodes {
		return Node{}, errors.New("节点数量超过限制")
	}
	if isNew {
		attachNewNodeToGroup(&next.Config, specNode.ID, strings.TrimSpace(input.GroupID))
	}
	syncDynamicGroups(&next)
	if err := next.Config.Validate(); err != nil {
		return Node{}, err
	}
	if err := validateImportedConfig(next.Config); err != nil {
		return Node{}, err
	}
	if err := n.session.reconfigure(ctx, next); err != nil {
		return Node{}, err
	}
	return n.buildNodeView(specNode, nil, n.detourLabelMap())
}

func (n *Nodes) CloneNode(ctx context.Context, id, newTag, detour string) (Node, error) {
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	idx := slices.IndexFunc(n.session.config.Nodes, func(node spec.Node) bool { return node.ID == id })
	if idx < 0 {
		return Node{}, errors.New("源节点不存在")
	}
	src := n.session.config.Nodes[idx]
	tag := strings.TrimSpace(newTag)
	if tag == "" {
		tag = src.DisplayName() + " (副本)"
	}
	if len(tag) > 256 || strings.ContainsFunc(tag, unicode.IsControl) {
		return Node{}, errors.New("节点名称无效")
	}
	cloneID, err := newManualNodeID()
	if err != nil {
		return Node{}, err
	}
	cloned := spec.Node{ID: cloneID, Tag: tag, Detour: strings.TrimSpace(detour), Outbound: slices.Clone(src.Outbound)}
	next := n.session.snapshot()
	next.Config.Nodes = append(slices.Clone(next.Config.Nodes), cloned)
	mirrorStaticGroupMembership(&next.Config, src.ID, cloned.ID)
	syncDynamicGroups(&next)
	if err := next.Config.Validate(); err != nil {
		return Node{}, err
	}
	if err := validateImportedConfig(next.Config); err != nil {
		return Node{}, err
	}
	if err := n.session.reconfigure(ctx, next); err != nil {
		return Node{}, err
	}
	return n.buildNodeView(cloned, nil, n.detourLabelMap())
}

func (n *Nodes) RemoveNode(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.snapshot()
	idx := slices.IndexFunc(next.Config.Nodes, func(node spec.Node) bool { return node.ID == id })
	if idx < 0 {
		return errors.New("节点不存在")
	}
	next.Config.Nodes = slices.Delete(slices.Clone(next.Config.Nodes), idx, idx+1)
	detachNodeReferences(&next, id)
	syncDynamicGroups(&next)
	if err := next.Config.Validate(); err != nil {
		return errors.New("其它节点前置代理、额外入站或规则仍引用此节点，请先移除对应引用")
	}
	next.Selected = filterValidSelections(next.Config, next.Selected)
	return n.session.reconfigure(ctx, next)
}

func (n *Nodes) SetAlias(ctx context.Context, id, alias string) error {
	alias = strings.TrimSpace(alias)
	if len(alias) > 256 || strings.ContainsFunc(alias, unicode.IsControl) {
		return errors.New("节点别名无效")
	}
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.snapshot()
	idx := slices.IndexFunc(next.Config.Nodes, func(node spec.Node) bool { return node.ID == id })
	if idx < 0 {
		return errors.New("节点不存在")
	}
	nodes := slices.Clone(next.Config.Nodes)
	nodes[idx].Alias = alias
	next.Config.Nodes = nodes
	groupsChanged := syncDynamicGroups(&next)
	if err := next.Config.Validate(); err != nil {
		return err
	}
	if groupsChanged {
		next.Selected = filterValidSelections(next.Config, next.Selected)
		return n.session.reconfigure(ctx, next)
	}
	return n.session.commit(next)
}

func buildWorkshopNode(input NodeInput) (spec.Node, bool, error) {
	tag := strings.TrimSpace(input.Tag)
	alias := strings.TrimSpace(input.Alias)
	if tag == "" || len(tag) > 256 || strings.ContainsFunc(tag, unicode.IsControl) {
		return spec.Node{}, false, errors.New("节点名称无效")
	}
	if len(alias) > 256 || strings.ContainsFunc(alias, unicode.IsControl) {
		return spec.Node{}, false, errors.New("节点别名无效")
	}
	sanitized, err := policy.SanitizeOutbound(json.RawMessage(strings.TrimSpace(input.OutboundJSON)))
	if err != nil {
		return spec.Node{}, false, err
	}
	id := strings.TrimSpace(input.ID)
	isNew := id == ""
	if isNew {
		id, err = newManualNodeID()
		if err != nil {
			return spec.Node{}, false, err
		}
	}
	return spec.Node{ID: id, Tag: tag, Alias: alias, Detour: strings.TrimSpace(input.Detour), Outbound: sanitized}, isNew, nil
}

func newManualNodeID() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", errors.New("无法生成节点标识")
	}
	return "m-" + hex.EncodeToString(buf[:]), nil
}

func upsertSpecNode(nodes []spec.Node, target spec.Node, isNew bool) []spec.Node {
	out := slices.Clone(nodes)
	if !isNew {
		for i, existing := range out {
			if existing.ID == target.ID {
				out[i] = target
				return out
			}
		}
	}
	return append(out, target)
}

func attachNewNodeToGroup(cfg *spec.RunSpec, nodeID, groupID string) {
	if len(cfg.Groups) == 0 {
		return
	}
	groups := slices.Clone(cfg.Groups)
	for i := range groups {
		if groups[i].ID == groupID && !isDynamicGroup(groups[i]) {
			groups[i].Members = append(slices.Clone(groups[i].Members), nodeID)
			cfg.Groups = groups
			return
		}
	}
	for i := range groups {
		if groups[i].Type == "select" && !isDynamicGroup(groups[i]) {
			groups[i].Members = append(slices.Clone(groups[i].Members), nodeID)
			cfg.Groups = groups
			return
		}
	}
}

func mirrorStaticGroupMembership(cfg *spec.RunSpec, srcID, dstID string) {
	groups := slices.Clone(cfg.Groups)
	for i := range groups {
		if !isDynamicGroup(groups[i]) && slices.Contains(groups[i].Members, srcID) {
			groups[i].Members = append(slices.Clone(groups[i].Members), dstID)
		}
	}
	cfg.Groups = groups
}

func detachNodeReferences(state *savedSession, id string) {
	delete(state.Favorites, id)
	for i := range state.Subs {
		nextIDs := slices.DeleteFunc(slices.Clone(state.Subs[i].NodeIDs), func(nid string) bool { return nid == id })
		state.Subs[i].NodeIDs = nextIDs
		state.Subs[i].View.NodeCount = len(nextIDs)
		if len(state.Subs[i].RawNodes) > 0 {
			state.Subs[i].RawNodes = slices.DeleteFunc(cloneSpecNodes(state.Subs[i].RawNodes), func(n spec.Node) bool { return n.ID == id })
		}
	}
	groups := slices.Clone(state.Config.Groups)
	for i := range groups {
		if isDynamicGroup(groups[i]) {
			continue
		}
		filtered := slices.DeleteFunc(slices.Clone(groups[i].Members), func(m string) bool { return m == id })
		if len(filtered) == 0 {
			filtered = []string{"__direct"}
		}
		groups[i].Members = filtered
	}
	state.Config.Groups = groups
}
