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
	state := n.session.declaredSnapshot()
	idx := slices.IndexFunc(state.Config.Nodes, func(node spec.Node) bool { return node.ID == id })
	if idx < 0 {
		return NodeDetail{}, errors.New("节点不存在")
	}
	node := state.Config.Nodes[idx]
	var pretty bytes.Buffer
	if json.Indent(&pretty, node.Outbound, "", "  ") != nil {
		pretty.Write(node.Outbound)
	}
	view, err := n.buildNodeView(node, nil, n.detourLabelMap(), n.session.omhyReadyFunc())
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
	next := n.session.declaredSnapshot()
	delete(next.Declarations.Unavailable, specNode.ID)
	next.Config.Nodes = upsertSpecNode(next.Config.Nodes, specNode, isNew)
	next.DeveloperAssets.claimNode(specNode.ID)
	if isNew && input.GroupID != "" {
		next.DeveloperAssets.claimGroup(strings.TrimSpace(input.GroupID))
	}
	if isNew {
		attachNewNodeToGroup(&next.Config, specNode.ID, strings.TrimSpace(input.GroupID))
	}
	syncDynamicGroups(&next)
	if err := n.session.reconfigureDeclared(ctx, next); err != nil {
		return Node{}, err
	}
	return n.buildNodeView(specNode, nil, n.detourLabelMap(), n.session.omhyReadyFunc())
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
	next := n.session.declaredSnapshot()
	next.Config.Nodes = append(slices.Clone(next.Config.Nodes), cloned)
	mirrorStaticGroupMembership(&next.Config, src.ID, cloned.ID)
	syncDynamicGroups(&next)
	if err := n.session.reconfigureDeclared(ctx, next); err != nil {
		return Node{}, err
	}
	return n.buildNodeView(cloned, nil, n.detourLabelMap(), n.session.omhyReadyFunc())
}

func (n *Nodes) RemoveNode(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.declaredSnapshot()
	idx := slices.IndexFunc(next.Config.Nodes, func(node spec.Node) bool { return node.ID == id })
	if idx < 0 {
		return errors.New("节点不存在")
	}
	if protectedNodeRefs(n.session.config)[id] {
		return errors.New("其它节点前置代理、额外入站或规则仍引用此节点，请先移除对应引用")
	}
	next.Config.Nodes = slices.Delete(next.Config.Nodes, idx, idx+1)
	detachNodeReferences(&next, id)
	return n.session.reconfigureDeclared(ctx, next)
}

func (n *Nodes) SetAlias(ctx context.Context, id, alias string) error {
	alias = strings.TrimSpace(alias)
	if len(alias) > 256 || strings.ContainsFunc(alias, unicode.IsControl) {
		return errors.New("节点别名无效")
	}
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.declaredSnapshot()
	idx := slices.IndexFunc(next.Config.Nodes, func(node spec.Node) bool { return node.ID == id })
	if idx < 0 {
		return errors.New("节点不存在")
	}
	nodes := slices.Clone(next.Config.Nodes)
	next.DeveloperAssets.claimNode(id)
	nodes[idx].Alias = alias
	next.Config.Nodes = nodes
	syncDynamicGroups(&next)
	if err := projectReferences(&next); err != nil {
		return err
	}
	if !slices.EqualFunc(n.session.config.Groups, next.Config.Groups, func(a, b spec.Group) bool { return slices.Equal(a.Members, b.Members) }) {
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
	state.DeveloperAssets.claimNode(id)
	// Raw snapshots remain the source baseline. Absence from the complete
	// declared graph records an explicit deletion while that source ID exists.
	purgeReferences(state, map[string]bool{id: true})
	syncOwnership(state)
}
