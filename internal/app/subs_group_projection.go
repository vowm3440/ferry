package app

import (
	"slices"

	"ferry/internal/spec"
)

// Removing a preferred proxy must never make DIRECT the selector's startup
// default. Include nested groups when deciding whether a fallback can go direct.
func groupsAllowingDirect(groups []spec.Group, unavailable map[string]bool) map[string]bool {
	direct := map[string]bool{"__direct": true}
	for {
		previous := len(direct)
		for _, g := range groups {
			if !direct[g.ID] && slices.ContainsFunc(g.Members, func(m string) bool { return !unavailable[m] && direct[m] }) {
				direct[g.ID] = true
			}
		}
		if len(direct) == previous {
			return direct
		}
	}
}

func reduceGroupMembers(g spec.Group, unavailable, direct map[string]bool) ([]string, bool) {
	active := slices.DeleteFunc(slices.Clone(g.Members), func(id string) bool { return unavailable[id] })
	if len(active) == len(g.Members) {
		return g.Members, false
	}
	if g.Type != "select" {
		active = slices.DeleteFunc(active, func(id string) bool { return direct[id] })
	}
	if len(active) == 0 {
		return []string{"__block"}, true
	}
	if direct[active[0]] {
		active = slices.DeleteFunc(active, func(id string) bool { return id == "__block" })
		active = append([]string{"__block"}, active...)
	}
	return active, true
}

func purgeGroupReferences(state *savedSession, removed map[string]bool) {
	direct := groupsAllowingDirect(state.Config.Groups, removed)
	for i := range state.Config.Groups {
		g := &state.Config.Groups[i]
		members, changed := reduceGroupMembers(*g, removed, direct)
		if !changed {
			continue
		}
		if keepPreferredMember(*g, members, state.Selected) {
			saveRef(&state.Selected, g.ID, g.Members[0])
		}
		g.Members = members
	}
	for group, target := range state.Selected {
		if removed[group] || removed[target] {
			delete(state.Selected, group)
		}
	}
}

func keepPreferredMember(g spec.Group, members []string, selected map[string]string) bool {
	return g.Type == "select" && selected[g.ID] == "" && len(g.Members) > 0 &&
		members[0] != g.Members[0] && slices.Contains(members, g.Members[0])
}
