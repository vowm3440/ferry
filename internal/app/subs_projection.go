package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"ferry/internal/spec"
	"ferry/internal/store"
)

// Turn a complete, editable graph into the only configuration the core sees.
// Validate the declared graph as well, so a filter cannot hide invalid input.
func projectReferences(state *savedSession) error {
	syncOwnership(state)
	filtering := slices.ContainsFunc(state.Subs, func(s savedSubscription) bool { return !s.Filter.isEmpty() }) || len(state.Declarations.Unavailable) > 0
	if filtering {
		syncDynamicGroups(state)
	}
	if err := state.Config.ValidateDeclaration(); err != nil {
		return err
	}
	declaredSelection := filterValidSelections(state.Config, state.Selected)
	state.Settings.ExtraInbounds = slices.Clone(state.Config.Inbound.ExtraInbounds)
	if !filtering {
		state.Selected = declaredSelection
		return validateProjection(state)
	}
	hidden, renamed, err := filterSourceNodes(state)
	if err != nil {
		return err
	}
	unavailable := state.Declarations.Unavailable
	state.Declarations = referenceDeclarations{Unavailable: unavailable}
	for id := range unavailable {
		hidden[id] = true
	}
	hideDependentNodes(state.Config, hidden)
	projectNodes(state, hidden, renamed)
	projectGroupMembers(state, hidden)
	projectTargets(state, hidden)
	projectUserChoices(state, hidden, declaredSelection)
	state.Settings.ExtraInbounds = slices.Clone(state.Config.Inbound.ExtraInbounds)
	return validateProjection(state)
}

func validateProjection(state *savedSession) error {
	if err := validateImportedConfig(state.Config); err != nil {
		return err
	}
	raw, err := json.Marshal(state)
	if err != nil || len(raw) > store.MaxBytes {
		return errors.New("配置无法编码或超过保存大小限制")
	}
	return nil
}

func filterSourceNodes(state *savedSession) (map[string]bool, map[string]string, error) {
	hidden, renamed := map[string]bool{}, map[string]string{}
	declaredTags := map[string]string{}
	for _, n := range state.Config.Nodes {
		declaredTags[n.ID] = n.Tag
	}
	for i := range state.Subs {
		sub := &state.Subs[i]
		if sub.Filter.isEmpty() {
			continue
		}
		rawNodes := sub.ownedSourceNodes()
		kept, _, err := applySubFilter(rawNodes, sub.Filter)
		if err != nil {
			return nil, nil, err
		}
		active := map[string]string{}
		for _, n := range kept {
			active[n.ID] = n.Tag
		}
		for _, raw := range rawNodes {
			if tag, ok := active[raw.ID]; !ok {
				hidden[raw.ID] = true
			} else if tag != raw.Tag && declaredTags[raw.ID] == raw.Tag {
				renamed[raw.ID] = tag
			}
		}
	}
	return hidden, renamed, nil
}

// A detour to a group is unavailable when none of its declared members can
// carry traffic. The validated graph is acyclic, including node/group edges.
func hideDependentNodes(cfg spec.RunSpec, hidden map[string]bool) {
	hops := map[string]string{}
	groups := map[string][]string{}
	for _, n := range cfg.Nodes {
		hops[n.ID], _ = n.EffectiveDetour()
	}
	for _, g := range cfg.Groups {
		groups[g.ID] = g.Members
	}
	available := map[string]bool{}
	var reachable func(string) bool
	reachable = func(id string) bool {
		if hidden[id] {
			return false
		}
		if result, ok := available[id]; ok {
			return result
		}
		ok := true
		if hop := hops[id]; hop != "" {
			ok = reachable(hop)
		} else if members, exists := groups[id]; exists {
			ok = slices.ContainsFunc(members, reachable)
		}
		available[id] = ok
		return ok
	}
	for _, n := range cfg.Nodes {
		if !reachable(n.ID) {
			hidden[n.ID] = true
		}
	}
}

func projectNodes(state *savedSession, hidden map[string]bool, renamed map[string]string) {
	active := make([]spec.Node, 0, len(state.Config.Nodes))
	raw := sourceNodesByID(state.Subs)
	for i, n := range state.Config.Nodes {
		if hidden[n.ID] {
			state.Declarations.HiddenNodes = append(state.Declarations.HiddenNodes, compactHiddenNode(i, n, raw))
			continue
		}
		if tag, ok := renamed[n.ID]; ok && tag != n.Tag {
			saveRef(&state.Declarations.NodeTags, n.ID, n.Tag)
			n.Tag = tag
		}
		active = append(active, n)
	}
	state.Config.Nodes = active
	syncOwnership(state)
}

func projectGroupMembers(state *savedSession, hidden map[string]bool) {
	sourceByNode := buildNodeSubIndex(state.Subs)
	direct := groupsAllowingDirect(state.Config.Groups, hidden)
	for i := range state.Config.Groups {
		g := &state.Config.Groups[i]
		if isDynamicGroup(*g) {
			g.Members = effectiveDynamicMembers(*g, state.Config.Nodes, sourceByNode, state.Selected[g.ID])
			continue
		}
		members, changed := reduceGroupMembers(*g, hidden, direct)
		if !changed {
			continue
		}
		saveRef(&state.Declarations.Members, g.ID, g.Members)
		if keepPreferredMember(*g, members, state.Selected) {
			saveRef(&state.Declarations.Selected, g.ID, "")
			saveRef(&state.Selected, g.ID, g.Members[0])
		}
		g.Members = members
	}
}

func projectTargets(state *savedSession, hidden map[string]bool) {
	for i := range state.Config.Rules {
		r := &state.Config.Rules[i]
		if r.Action == "proxy" && hidden[r.TargetID] {
			saveRef(&state.Declarations.RuleTargets, r.ID, r.TargetID)
			r.Action, r.TargetID = "block", ""
		}
	}
	for i := range state.Config.Inbound.ExtraInbounds {
		b := &state.Config.Inbound.ExtraInbounds[i]
		if hidden[b.Target] || b.Target == "proxy" && len(state.Config.Groups) == 0 && len(state.Config.Nodes) == 0 {
			saveRef(&state.Declarations.InboundTargets, b.ID, b.Target)
			b.Target = "block"
		}
	}
}

func projectUserChoices(state *savedSession, hidden map[string]bool, declared map[string]string) {
	for id, on := range state.Favorites {
		if hidden[id] {
			saveRef(&state.Declarations.Favorites, id, on)
			delete(state.Favorites, id)
		}
	}
	active := filterValidSelections(state.Config, state.Selected)
	for group, target := range declared {
		if active[group] == "" {
			saveRef(&state.Declarations.Selected, group, target)
		}
	}
	state.Selected = active
}

func (s *Session) reconfigureDeclared(ctx context.Context, next savedSession) error {
	if err := projectReferences(&next); err != nil {
		return err
	}
	return s.reconfigure(ctx, next)
}
