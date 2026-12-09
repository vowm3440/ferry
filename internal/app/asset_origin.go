package app

import (
	"slices"

	"ferry/internal/spec"
)

// Only assets created by Core.Configure can be replaced automatically.
type developerAssets struct {
	Nodes  []string `json:"nodes,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

func (a developerAssets) clone() developerAssets {
	return developerAssets{Nodes: slices.Clone(a.Nodes), Groups: slices.Clone(a.Groups)}
}

func declaredDeveloperAssets(cfg spec.RunSpec) developerAssets {
	var origins developerAssets
	for _, n := range cfg.Nodes {
		origins.Nodes = append(origins.Nodes, n.ID)
	}
	for _, g := range cfg.Groups {
		origins.Groups = append(origins.Groups, g.ID)
	}
	return origins
}

func (a *developerAssets) claimNode(id string) {
	a.Nodes = slices.DeleteFunc(a.Nodes, func(mark string) bool { return mark == id })
}

func (a *developerAssets) claimGroup(id string) {
	a.Groups = slices.DeleteFunc(a.Groups, func(mark string) bool { return mark == id })
}

func prepareFirstSubscription(state *savedSession) {
	origins := state.DeveloperAssets
	if len(origins.Nodes)+len(origins.Groups) == 0 {
		return
	}
	cfg := &state.Config
	keep := requiredAssetIDs(*state)
	cfg.Nodes = slices.DeleteFunc(cfg.Nodes, func(n spec.Node) bool { return !keep[n.ID] && slices.Contains(origins.Nodes, n.ID) })
	cfg.Groups = slices.DeleteFunc(cfg.Groups, func(g spec.Group) bool { return !keep[g.ID] && slices.Contains(origins.Groups, g.ID) })
	state.DeveloperAssets = developerAssets{}
}

func requiredAssetIDs(state savedSession) map[string]bool {
	edges := map[string][]string{}
	var roots []string
	for _, n := range state.Config.Nodes {
		if !slices.Contains(state.DeveloperAssets.Nodes, n.ID) {
			roots = append(roots, n.ID)
		}
		if detour, _ := n.EffectiveDetour(); detour != "" {
			edges[n.ID] = []string{detour}
		}
	}
	for _, g := range state.Config.Groups {
		if !slices.Contains(state.DeveloperAssets.Groups, g.ID) {
			roots = append(roots, g.ID)
		}
		// Dynamic membership will be regenerated from the post-import inventory.
		if !isDynamicGroup(g) {
			edges[g.ID] = g.Members
		}
	}
	for _, r := range state.Config.Rules {
		if r.ID != spec.BuiltinDefaultRuleID {
			roots = append(roots, r.TargetID)
		}
	}
	for _, b := range state.Config.Inbound.ExtraInbounds {
		roots = append(roots, b.Target)
	}
	for _, sc := range state.Settings.Scenes {
		roots = append(roots, sc.PrimaryOutbound)
	}
	for id, on := range state.Favorites {
		if on {
			roots = append(roots, id)
		}
	}
	for group, node := range state.Selected {
		roots = append(roots, group, node)
	}
	return reachableAssetIDs(roots, edges)
}

func reachableAssetIDs(roots []string, edges map[string][]string) map[string]bool {
	keep := map[string]bool{}
	for len(roots) > 0 {
		id := roots[len(roots)-1]
		roots = roots[:len(roots)-1]
		if id == "" || keep[id] {
			continue
		}
		keep[id] = true
		roots = append(roots, edges[id]...)
	}
	return keep
}

func validDeveloperAssets(state savedSession) bool {
	// First import consumes all developer ownership. No subscribed resource
	// may be designated a disposable startup example by a saved file.
	a := state.DeveloperAssets
	if len(a.Nodes)+len(a.Groups) == 0 {
		return true
	}
	if len(state.Subs) != 0 || len(a.Nodes) > len(state.Config.Nodes) || len(a.Groups) > len(state.Config.Groups) {
		return false
	}
	known := declaredDeveloperAssets(state.Config)
	return distinctKnownIDs(a.Nodes, known.Nodes) && distinctKnownIDs(a.Groups, known.Groups)
}

func distinctKnownIDs(ids, known []string) bool {
	allowed := make(map[string]bool, len(known))
	for _, id := range known {
		allowed[id] = true
	}
	for _, id := range ids {
		if !allowed[id] {
			return false
		}
		delete(allowed, id)
	}
	return true
}
