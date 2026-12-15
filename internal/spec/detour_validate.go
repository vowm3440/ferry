package spec

import (
	"encoding/json"
	"errors"
	"strings"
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
	return n.ResolveDetour(meta.Detour)
}

func (n Node) ResolveDetour(embedded string) (string, error) {
	if n.Detour != "" && embedded != "" && n.Detour != embedded {
		return "", errors.New("节点前置代理配置冲突")
	}
	if n.Detour != "" {
		return n.Detour, nil
	}
	return embedded, nil
}

// OutboundType returns the sing-box outbound type string for the node.
func (n Node) OutboundType() string {
	var meta struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(n.Outbound, &meta)
	return meta.Type
}

func validateDetours(detours map[string]string, ids map[string]bool, groups map[string]Group) error {
	for id, target := range detours {
		if !validID(target) {
			return errors.New("前置代理标识无效")
		}
		switch strings.ToLower(target) {
		case "direct", "__direct", "block", "__block", "reject":
			return errors.New("前置代理不能指向直连或拦截")
		}
		if target == id {
			return errors.New("前置代理不能指向节点自身")
		}
		if !ids[target] {
			return errors.New("前置代理指向的节点或分组不存在")
		}
	}
	return checkDetourGraph(detours, groups)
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
