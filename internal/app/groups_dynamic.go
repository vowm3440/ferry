package app

import (
	"regexp"
	"slices"

	"ferry/internal/spec"
)

func isDynamicGroup(g spec.Group) bool {
	return g.MatchRegex != "" || g.ExcludeRegex != "" || len(g.SourceSubIDs) > 0
}

func removeDynamicSource(state *savedSession, id string) {
	for i := range state.Config.Groups {
		g := &state.Config.Groups[i]
		if !slices.Contains(g.SourceSubIDs, id) {
			continue
		}
		g.SourceSubIDs = slices.DeleteFunc(slices.Clone(g.SourceSubIDs), func(source string) bool { return source == id })
		if len(g.SourceSubIDs) == 0 {
			// Removing the last source must not turn a scoped selector into
			// an unrestricted one that sends traffic through another feed.
			g.MatchRegex, g.ExcludeRegex = "", ""
			g.Members = []string{"__block"}
		}
	}
}

// syncDynamicGroups recomputes member lists for any regex-driven strategy groups
// whenever nodes or subscriptions change, keeping RunSpec always valid.
func syncDynamicGroups(state *savedSession) bool {
	if len(state.Config.Groups) == 0 {
		return false
	}
	nodeSub := buildNodeSubIndex(state.Subs)
	groups := slices.Clone(state.Config.Groups)
	changed := false
	for i := range groups {
		if !isDynamicGroup(groups[i]) {
			continue
		}
		matched := effectiveDynamicMembers(groups[i], state.Config.Nodes, nodeSub, state.Selected[groups[i].ID])
		if !slices.Equal(groups[i].Members, matched) {
			groups[i].Members = matched
			changed = true
		}
	}
	if changed {
		state.Config.Groups = groups
	}
	return changed
}

func buildNodeSubIndex(subs []savedSubscription) map[string]string {
	index := make(map[string]string)
	for _, sub := range subs {
		for _, id := range sub.NodeIDs {
			index[id] = sub.View.ID
		}
	}
	return index
}

func effectiveDynamicMembers(g spec.Group, nodes []spec.Node, owners map[string]string, selected string) []string {
	matched := matchDynamicMembers(g, nodes, owners)
	if len(matched) == 0 {
		return []string{"__block"}
	}
	offeredBlock := len(g.Members) > 1 && g.Members[0] == "__block"
	if g.Type == "select" && (selected == "__block" || offeredBlock) {
		// An explicitly retained block remains an available member when the
		// user switches to a proxy. Selections change independently of the
		// running group's membership. A temporary block-only group is distinct.
		return append([]string{"__block"}, matched...)
	}
	return matched
}

func matchDynamicMembers(g spec.Group, nodes []spec.Node, nodeSub map[string]string) []string {
	var incRe, excRe *regexp.Regexp
	if g.MatchRegex != "" {
		incRe, _ = regexp.Compile(g.MatchRegex)
	}
	if g.ExcludeRegex != "" {
		excRe, _ = regexp.Compile(g.ExcludeRegex)
	}
	allowedSubs := map[string]bool{}
	for _, id := range g.SourceSubIDs {
		allowedSubs[id] = true
	}
	members := make([]string, 0, len(nodes))
	for _, node := range nodes {
		if len(allowedSubs) > 0 && !allowedSubs[nodeSub[node.ID]] {
			continue
		}
		label := node.DisplayName()
		if incRe != nil && !incRe.MatchString(label) && !incRe.MatchString(node.Tag) {
			continue
		}
		if excRe != nil && (excRe.MatchString(label) || excRe.MatchString(node.Tag)) {
			continue
		}
		members = append(members, node.ID)
	}
	return members
}
