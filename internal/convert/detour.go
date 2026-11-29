package convert

import (
	"slices"
	"strings"
	"unicode"

	"ferry/internal/spec"
)

type pendingDetour struct {
	nodeID     string
	targetName string
	line       int
}

func parseDetourField(raw any) (string, string) {
	if raw == nil {
		return "", ""
	}
	text, ok := raw.(string)
	if !ok {
		return "", "前置代理参数必须是字符串"
	}
	text = strings.TrimSpace(text)
	if len(text) > 256 || strings.ContainsFunc(text, unicode.IsControl) {
		return "", "前置代理名称无效"
	}
	return text, ""
}

func resolveDocumentDetours(result *Result, pending []pendingDetour, nodeNames map[string]string) {
	if len(pending) == 0 {
		return
	}
	allNames := make(map[string]string, len(nodeNames)+len(result.Groups))
	for k, v := range nodeNames {
		allNames[k] = v
	}
	for _, g := range result.Groups {
		allNames[g.Name] = g.ID
	}
	invalid := map[string]bool{}
	lineByID := map[string]int{}
	byID := map[string]int{}
	for i, n := range result.Nodes {
		byID[n.ID] = i
	}
	for _, p := range pending {
		lineByID[p.nodeID] = p.line
		reason := assignDetourTarget(result, byID, allNames, p)
		if reason != "" {
			invalid[p.nodeID] = true
			result.Skipped = append(result.Skipped, Skipped{Line: p.line, Reason: reason})
		}
	}
	pruneInvalidDetours(result, invalid, lineByID)
}

func assignDetourTarget(result *Result, byID map[string]int, allNames map[string]string, p pendingDetour) string {
	lower := strings.ToLower(p.targetName)
	if lower == "direct" || lower == "__direct" || lower == "block" || lower == "__block" || lower == "reject" {
		return "前置代理不能指向直连或拦截，已跳过该链式节点"
	}
	targetID, ok := allNames[p.targetName]
	if !ok || targetID == "__direct" || targetID == "__block" {
		return "前置代理目标不存在，已跳过该链式节点"
	}
	if targetID == p.nodeID {
		return "前置代理不能指向节点自身，已跳过该链式节点"
	}
	result.Nodes[byID[p.nodeID]].Detour = targetID
	return ""
}

func pruneInvalidDetours(result *Result, invalid map[string]bool, lineByID map[string]int) {
	for {
		removed := false
		for i := range result.Nodes {
			n := &result.Nodes[i]
			if invalid[n.ID] || n.Detour == "" {
				continue
			}
			if invalid[n.Detour] {
				invalid[n.ID] = true
				result.Skipped = append(result.Skipped, Skipped{Line: lineByID[n.ID], Reason: "前置代理目标无效，已跳过该链式节点"})
				removed = true
			}
		}
		if !removed {
			break
		}
	}
	filterResultNodes(result, invalid)
	validateDetourCyclesOnImport(result, lineByID)
}

func validateDetourCyclesOnImport(result *Result, lineByID map[string]int) {
	for {
		cfg := spec.Default()
		cfg.Nodes, cfg.Groups = result.Nodes, result.Groups
		if cfg.Validate() == nil {
			return
		}
		dropped := false
		for _, n := range result.Nodes {
			if n.Detour == "" {
				continue
			}
			trial := spec.Default()
			trial.Nodes = slices.DeleteFunc(slices.Clone(result.Nodes), func(item spec.Node) bool { return item.ID == n.ID })
			trial.Groups = pruneGroupMembers(result.Groups, map[string]bool{n.ID: true})
			if trial.Validate() == nil {
				result.Skipped = append(result.Skipped, Skipped{Line: lineByID[n.ID], Reason: "链式前置代理存在环路或跳数超过 4 跳，已跳过该节点"})
				filterResultNodes(result, map[string]bool{n.ID: true})
				return
			}
		}
		// Fallback: drop remaining chained nodes involved in multi-node cycles.
		for _, n := range result.Nodes {
			if n.Detour != "" {
				result.Skipped = append(result.Skipped, Skipped{Line: lineByID[n.ID], Reason: "链式前置代理存在环路或跳数超过 4 跳，已跳过该节点"})
				filterResultNodes(result, map[string]bool{n.ID: true})
				dropped = true
				break
			}
		}
		if !dropped {
			return
		}
	}
}

func filterResultNodes(result *Result, invalid map[string]bool) {
	if len(invalid) == 0 {
		return
	}
	result.Nodes = slices.DeleteFunc(result.Nodes, func(n spec.Node) bool { return invalid[n.ID] })
	result.Groups = pruneGroupMembers(result.Groups, invalid)
}

func pruneGroupMembers(groups []spec.Group, invalid map[string]bool) []spec.Group {
	dropped := map[string]bool{}
	for k, v := range invalid {
		dropped[k] = v
	}
	out := make([]spec.Group, 0, len(groups))
	for _, g := range groups {
		g.Members = slices.DeleteFunc(slices.Clone(g.Members), func(id string) bool { return dropped[id] })
		if len(g.Members) == 0 {
			dropped[g.ID] = true
			continue
		}
		out = append(out, g)
	}
	return out
}
