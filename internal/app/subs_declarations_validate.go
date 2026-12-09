package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"ferry/internal/spec"
)

var errReferences = errors.New("已保存的订阅来源或引用声明不一致")

// v1 saved only the active graph and immutable upstream nodes. Preserve
// surviving edits and recover filtered source nodes; lost references cannot
// be inferred from a legacy direct/proxy fallback.
func initializeLegacyReferences(state *savedSession) error {
	state.Declarations = referenceDeclarations{}
	initializeLegacySources(state)
	seen := map[string]bool{}
	for _, n := range state.Config.Nodes {
		seen[n.ID] = true
	}
	for i := range state.Subs {
		sub := &state.Subs[i]
		if sub.Filter.isEmpty() {
			continue
		}
		rawNodes := sub.ownedSourceNodes()
		active, _, err := applySubFilter(rawNodes, sub.Filter)
		if err != nil {
			return err
		}
		filtered := map[string]string{}
		for _, n := range active {
			filtered[n.ID] = n.Tag
		}
		for _, n := range rawNodes {
			if !seen[n.ID] && filtered[n.ID] == "" {
				state.Config.Nodes = append(state.Config.Nodes, n)
				seen[n.ID] = true
			} else if filtered[n.ID] != n.Tag {
				for j := range state.Config.Nodes {
					item := &state.Config.Nodes[j]
					if item.ID == n.ID && item.Tag == filtered[n.ID] {
						item.Tag = n.Tag
					}
				}
			}
		}
	}
	deleted := map[string]bool{}
	includeDeletedSources(*state, deleted)
	purgeReferences(state, deleted)
	syncOwnership(state)
	syncDynamicGroups(state)
	return projectReferences(state)
}

func validateReferenceDeclarations(input savedSession) error {
	state := input
	state.Config = input.Config.Clone()
	state.Subs = slices.Clone(input.Subs)
	state.Favorites = maps.Clone(input.Favorites)
	state.Selected = maps.Clone(input.Selected)
	state.Declarations = input.Declarations.clone()
	if !expandReferences(&state) || !validReferenceSources(state) {
		return errReferences
	}
	for id, disabled := range state.Declarations.Unavailable {
		if !disabled || !slices.ContainsFunc(state.Config.Nodes, func(n spec.Node) bool { return n.ID == id }) {
			return errReferences
		}
	}
	if err := projectReferences(&state); err != nil {
		return errReferences
	}
	// Earlier v2 snapshots may store an unchanged hidden source by value.
	// The expanded graph has already passed all checks, so compare canonical forms.
	original := input.Declarations.clone()
	raw := sourceNodesByID(state.Subs)
	for i, h := range original.HiddenNodes {
		if h.SourceID == "" {
			original.HiddenNodes[i] = compactHiddenNode(h.Index, h.Node, raw)
		}
	}
	if !sameSavedValue(original, state.Declarations) || !sameSavedValue(input.Config, state.Config) ||
		!maps.Equal(input.Selected, state.Selected) || !maps.Equal(input.Favorites, state.Favorites) {
		return errReferences
	}
	for i := range state.Subs {
		if !slices.Equal(input.Subs[i].NodeIDs, state.Subs[i].NodeIDs) || !slices.Equal(input.Subs[i].GroupIDs, state.Subs[i].GroupIDs) {
			return errReferences
		}
	}
	return nil
}

func sameSavedValue(a, b any) bool {
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && bytes.Equal(x, y)
}

// Raw objects may have been explicitly deleted or overridden. Check their
// original content too before retaining credentials or accepting a backup.
func validReferenceSources(state savedSession) bool {
	known := map[string]bool{}
	for _, sub := range state.Subs {
		if !validSourceFragment(sub) {
			return false
		}
		for _, n := range sub.ownedSourceNodes() {
			if known[n.ID] {
				return false
			}
			known[n.ID] = true
		}
		for _, g := range sub.RawGroups {
			if known[g.ID] {
				return false
			}
			known[g.ID] = true
		}
	}
	return true
}

func validSourceFragment(sub savedSubscription) bool {
	required := sourceReferences(sub.RawNodes, sub.RawGroups)
	if !slices.Equal(required, sub.SourceRefs) || !distinctKnownIDs(sub.ShadowedNodeIDs, nodeIDs(sub.RawNodes)) {
		return false
	}
	external := make(map[string]bool, len(required))
	for _, id := range required {
		external[id] = true
	}
	return spec.ValidateSourceObjects(sub.RawNodes, sub.RawGroups, external) == nil
}

// The converter resolves source names before ownership deduplication. Keep
// the exact foreign IDs used by a fragment; they can outlive the owning
// subscription in the immutable source, but never authorize core egress.
func sourceReferences(nodes []spec.Node, groups []spec.Group) []string {
	refs := map[string]bool{}
	for _, n := range nodes {
		if target, _ := n.EffectiveDetour(); target != "" {
			refs[target] = true
		}
	}
	for _, g := range groups {
		for _, id := range g.Members {
			refs[id] = true
		}
	}
	for _, n := range nodes {
		delete(refs, n.ID)
	}
	for _, g := range groups {
		delete(refs, g.ID)
	}
	delete(refs, "__block")
	delete(refs, "__direct")
	return slices.Sorted(maps.Keys(refs))
}
