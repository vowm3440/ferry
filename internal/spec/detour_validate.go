package spec

import (
	"encoding/json"
	"errors"
	"strings"

	"ferry/internal/spec/policy"
)

// EffectiveDetour returns the node's detour target ID from either Node.Detour
// or the embedded outbound JSON, rejecting conflicting values.
func (n Node) EffectiveDetour() (string, error) {
	var meta struct {
		Detour string `json:"detour"`
	}
	if len(n.Outbound) > 0 && json.Unmarshal(n.Outbound, &meta) != nil {
		return "", errors.New("节点出站配置无效")
	}
	if n.Detour != "" && meta.Detour != "" && n.Detour != meta.Detour {
		return "", errors.New("节点前置代理配置冲突")
	}
	if n.Detour != "" {
		return n.Detour, nil
	}
	return meta.Detour, nil
}

// OutboundType returns the sing-box outbound type string for the node.
func (n Node) OutboundType() string {
	var meta struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(n.Outbound, &meta)
	return meta.Type
}

func (s RunSpec) validateDetours() error { return s.validateDetoursWith(nil) }

func (s RunSpec) validateDetoursWith(external map[string]bool) error {
	nodes := make(map[string]Node, len(s.Nodes)+len(external))
	for id := range external {
		nodes[id] = Node{ID: id}
	}
	groups := make(map[string]Group, len(s.Groups))
	detours := make(map[string]string)
	for _, g := range s.Groups {
		groups[g.ID] = g
	}
	for _, n := range s.Nodes {
		nodes[n.ID] = n
	}
	for _, n := range s.Nodes {
		target, err := n.EffectiveDetour()
		if err != nil {
			return err
		}
		if target == "" {
			continue
		}
		if err := validateDetourTarget(n, target, nodes, groups); err != nil {
			return err
		}
		detours[n.ID] = target
	}
	return checkDetourGraph(detours, groups)
}

func validateDetourTarget(n Node, target string, nodes map[string]Node, groups map[string]Group) error {
	if !policy.DetourSupported(n.OutboundType()) {
		return errors.New("当前节点协议不支持链式前置代理")
	}
	if !validID(target) {
		return errors.New("前置代理标识无效")
	}
	switch strings.ToLower(target) {
	case "direct", "__direct", "block", "__block", "reject":
		return errors.New("前置代理不能指向直连或拦截")
	}
	if target == n.ID {
		return errors.New("前置代理不能指向节点自身")
	}
	if _, ok := nodes[target]; !ok {
		if _, ok := groups[target]; !ok {
			return errors.New("前置代理指向的节点或分组不存在")
		}
	}
	return nil
}

func checkDetourGraph(detours map[string]string, groups map[string]Group) error {
	visiting := make(map[string]bool)
	memo := make(map[string]int)
	for id := range detours {
		hops, err := measureDetourHops(id, detours, groups, visiting, memo)
		if err != nil {
			return err
		}
		if hops > MaxDetourHops {
			return errors.New("链式代理跳数超过限制（最多 4 跳）")
		}
	}
	return nil
}

func measureDetourHops(id string, detours map[string]string, groups map[string]Group, visiting map[string]bool, memo map[string]int) (int, error) {
	if visiting[id] {
		return 0, errors.New("前置代理存在循环引用")
	}
	if hops, ok := memo[id]; ok {
		return hops, nil
	}
	visiting[id] = true
	defer func() { visiting[id] = false }()
	hops := 0
	if target, ok := detours[id]; ok {
		child, err := measureDetourHops(target, detours, groups, visiting, memo)
		if err != nil {
			return 0, err
		}
		hops = child + 1
	} else if group, ok := groups[id]; ok {
		for _, member := range group.Members {
			child, err := measureDetourHops(member, detours, groups, visiting, memo)
			if err != nil {
				return 0, err
			}
			hops = max(hops, child)
		}
	}
	memo[id] = hops
	return hops, nil
}
