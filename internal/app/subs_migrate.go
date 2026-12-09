package app

import (
	"bytes"
	"maps"
	"slices"

	"ferry/internal/spec"
)

// A full refresh may replace content-addressed IDs. Match exact IDs first;
// only a unique old and new raw source name can establish a replacement.
func sourceReplacements[T any](old, fresh []T, identity func(T) (string, string)) map[string]string {
	oldCount, newCount := map[string]int{}, map[string]int{}
	byName := map[string]string{}
	current := map[string]bool{}
	for _, v := range old {
		_, name := identity(v)
		oldCount[name]++
	}
	for _, v := range fresh {
		id, name := identity(v)
		current[id] = true
		newCount[name]++
		byName[name] = id
	}
	mapped := map[string]string{}
	oldIDs := map[string]bool{}
	for _, v := range old {
		id, _ := identity(v)
		oldIDs[id] = true
	}
	for _, v := range old {
		id, name := identity(v)
		if current[id] {
			mapped[id] = id
		} else if oldCount[name] == 1 && newCount[name] == 1 && !oldIDs[byName[name]] {
			mapped[id] = byName[name]
		}
	}
	return mapped
}

func nodeIdentity(n spec.Node) (string, string)   { return n.ID, n.Tag }
func groupIdentity(g spec.Group) (string, string) { return g.ID, g.Name }

func updateSource(state *savedSession, sub *savedSubscription, nodes []spec.Node, groups []spec.Group) {
	oldNodes := sub.ownedSourceNodes()
	oldGroups := sub.RawGroups
	newIDs := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		newIDs[n.ID] = true
	}
	sub.ShadowedNodeIDs = slices.DeleteFunc(sub.ShadowedNodeIDs, func(id string) bool { return !newIDs[id] })
	sub.RawNodes, sub.RawGroups = spec.CloneNodes(nodes), spec.CloneGroups(groups)
	sub.SourceRefs = sourceReferences(sub.RawNodes, sub.RawGroups)
	newNodes := sub.ownedSourceNodes()
	mapped := sourceReplacements(oldNodes, newNodes, nodeIdentity)
	maps.Copy(mapped, sourceReplacements(oldGroups, groups, groupIdentity))
	removed := map[string]bool{}
	for _, n := range oldNodes {
		if mapped[n.ID] == "" {
			removed[n.ID] = true
		}
	}
	for _, g := range oldGroups {
		if mapped[g.ID] == "" {
			removed[g.ID] = true
		}
	}
	state.Config.Nodes = refreshObjects(state.Config.Nodes, oldNodes, newNodes, mapped, nodeIdentity, mergeNodeOverride)
	state.Config.Groups = refreshObjects(state.Config.Groups, oldGroups, spec.CloneGroups(groups), mapped, groupIdentity, mergeGroupOverride)
	rewriteReferences(state, mapped)
	includeDeletedSources(*state, removed)
	purgeReferences(state, removed)
	syncOwnership(state)
}

// An upstream change can introduce a new reference to an object the user
// already deleted, including one owned by another feed. The raw snapshot
// keeps its upstream meaning. Missing declared owners cannot route traffic.
func includeDeletedSources(state savedSession, removed map[string]bool) {
	present := map[string]bool{}
	for _, n := range state.Config.Nodes {
		present[n.ID] = true
	}
	for _, g := range state.Config.Groups {
		present[g.ID] = true
	}
	for _, sub := range state.Subs {
		for _, id := range sub.SourceRefs {
			if !present[id] {
				removed[id] = true
			}
		}
		for _, n := range sub.ownedSourceNodes() {
			if !present[n.ID] {
				removed[n.ID] = true
			}
		}
		for _, g := range sub.RawGroups {
			if !present[g.ID] {
				removed[g.ID] = true
			}
		}
	}
}

// Retain position and explicit user deletions even when an updated feed
// still contains a deleted object. A genuinely new upstream object appends.
func refreshObjects[T any](declared, old, fresh []T, mapped map[string]string, identity func(T) (string, string), merge func(T, T, T) T) []T {
	oldByID, newByID := map[string]T{}, map[string]T{}
	seen := map[string]bool{}
	for _, v := range old {
		id, _ := identity(v)
		oldByID[id] = v
		if m := mapped[id]; m != "" {
			seen[m] = true
		}
	}
	for _, v := range fresh {
		id, _ := identity(v)
		newByID[id] = v
	}
	out := make([]T, 0, len(declared))
	for _, v := range declared {
		id, _ := identity(v)
		source, owned := oldByID[id]
		if !owned {
			out = append(out, v)
			continue
		}
		if replacement, ok := newByID[mapped[id]]; ok {
			out = append(out, merge(v, source, replacement))
		}
	}
	for _, v := range fresh {
		id, _ := identity(v)
		if !seen[id] {
			out = append(out, v)
		}
	}
	return out
}

func mergeNodeOverride(v, old, fresh spec.Node) spec.Node {
	if v.Tag != old.Tag {
		fresh.Tag = v.Tag
	}
	if v.Alias != old.Alias {
		fresh.Alias = v.Alias
	}
	// Compare the transport separately from the detour field embedded by
	// imported documents. An explicit user clear must also strip that field.
	previous, _ := stripOutboundDetour(old.Outbound)
	edited, _ := stripOutboundDetour(v.Outbound)
	if !bytes.Equal(previous, edited) {
		fresh.Outbound = slices.Clone(v.Outbound)
	}
	currentHop, _ := v.EffectiveDetour()
	previousHop, _ := old.EffectiveDetour()
	if currentHop != previousHop {
		fresh.Outbound, _ = stripOutboundDetour(fresh.Outbound)
		fresh.Detour = currentHop
	}
	return fresh
}

func mergeGroupOverride(v, old, fresh spec.Group) spec.Group {
	members := fresh.Members
	if !slices.Equal(v.Members, old.Members) {
		members = v.Members
	}
	// Members have their own update lifecycle. Reuse the remote attributes
	// unless the user changed the strategy, label or probe configuration.
	if !sameGroupOptions(v, old) {
		id := fresh.ID
		fresh = v
		fresh.ID = id
	}
	fresh.Members = members
	return fresh
}

func sameGroupOptions(a, b spec.Group) bool {
	return a.Name == b.Name && a.Type == b.Type && a.TestURL == b.TestURL &&
		a.Interval == b.Interval && a.Tolerance == b.Tolerance && a.StickyFallback == b.StickyFallback &&
		a.InterruptExist == b.InterruptExist && a.MatchRegex == b.MatchRegex && a.ExcludeRegex == b.ExcludeRegex &&
		slices.Equal(a.SourceSubIDs, b.SourceSubIDs)
}

func rewriteReferences(state *savedSession, mapped map[string]string) {
	target := func(id string) string {
		if m := mapped[id]; m != "" {
			return m
		}
		return id
	}
	for i := range state.Config.Nodes {
		n := &state.Config.Nodes[i]
		hop, _ := n.EffectiveDetour()
		if replacement := target(hop); replacement != hop {
			n.Detour = replacement
			n.Outbound, _ = stripOutboundDetour(n.Outbound)
		}
	}
	for i := range state.Config.Groups {
		g := &state.Config.Groups[i]
		for j, id := range g.Members {
			g.Members[j] = target(id)
		}
	}
	for i := range state.Config.Rules {
		r := &state.Config.Rules[i]
		r.TargetID = target(r.TargetID)
	}
	for i := range state.Config.Inbound.ExtraInbounds {
		b := &state.Config.Inbound.ExtraInbounds[i]
		b.Target = target(b.Target)
	}
	for i := range state.Settings.Scenes {
		sc := &state.Settings.Scenes[i]
		sc.PrimaryOutbound = target(sc.PrimaryOutbound)
	}
	favorites := map[string]bool{}
	for id, v := range state.Favorites {
		favorites[target(id)] = v
	}
	state.Favorites = favorites
	selected := map[string]string{}
	for id, v := range state.Selected {
		selected[target(id)] = target(v)
	}
	state.Selected = selected
	disabled := state.Declarations.Unavailable
	state.Declarations.Unavailable = nil
	for id := range disabled {
		saveRef(&state.Declarations.Unavailable, target(id), true)
	}
}

func purgeReferences(state *savedSession, removed map[string]bool) {
	if len(removed) == 0 {
		return
	}
	for id := range removed {
		delete(state.Favorites, id)
		delete(state.Declarations.Unavailable, id)
	}
	for i := range state.Config.Nodes {
		n := &state.Config.Nodes[i]
		hop, _ := n.EffectiveDetour()
		if removed[hop] {
			saveRef(&state.Declarations.Unavailable, n.ID, true)
			n.Detour = ""
			n.Outbound, _ = stripOutboundDetour(n.Outbound)
		}
	}
	purgeGroupReferences(state, removed)
	for i := range state.Config.Rules {
		r := &state.Config.Rules[i]
		if removed[r.TargetID] {
			r.Action, r.TargetID = "block", ""
		}
	}
	for i := range state.Config.Inbound.ExtraInbounds {
		b := &state.Config.Inbound.ExtraInbounds[i]
		if removed[b.Target] || b.Target == "proxy" && len(state.Config.Groups) == 0 && len(state.Config.Nodes) == 0 {
			b.Target = "block"
		}
	}
	for i := range state.Settings.Scenes {
		sc := &state.Settings.Scenes[i]
		if removed[sc.PrimaryOutbound] {
			sc.PrimaryOutbound = ""
			sc.Enabled = false
		}
	}
}
