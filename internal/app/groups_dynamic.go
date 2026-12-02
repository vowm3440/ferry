package app

import (
	"regexp"
	"slices"

	"ferry/internal/spec"
)

func isDynamicGroup(g spec.Group) bool {
	return g.MatchRegex != "" || g.ExcludeRegex != "" || len(g.SourceSubIDs) > 0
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
		matched := matchDynamicMembers(groups[i], state.Config.Nodes, nodeSub)
		if len(matched) == 0 {
			matched = []string{"__direct"}
		}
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
