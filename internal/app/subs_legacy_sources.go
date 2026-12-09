package app

import (
	"slices"

	"ferry/internal/spec"
)

// v1 deduplicated against visible nodes only. Give the recorded active owner
// precedence over a filtered occurrence, keeping both immutable raw fragments.
// For an ID absent from the active graph, the earliest source keeps ownership.
func initializeLegacySources(state *savedSession) {
	owners := make(map[string]string)
	for _, n := range state.Config.Nodes {
		owners[n.ID] = "" // an active manual node also has precedence
	}
	for _, sub := range state.Subs {
		for _, id := range sub.NodeIDs {
			owners[id] = sub.View.ID
		}
	}
	for i := range state.Subs {
		sub := &state.Subs[i]
		if sub.RawNodes == nil {
			for _, n := range state.Config.Nodes {
				if slices.Contains(sub.NodeIDs, n.ID) {
					sub.RawNodes = append(sub.RawNodes, n)
				}
			}
		}
		for _, g := range state.Config.Groups {
			if slices.Contains(sub.GroupIDs, g.ID) {
				sub.RawGroups = append(sub.RawGroups, g)
			}
		}
		for _, n := range sub.RawNodes {
			if owner, known := owners[n.ID]; known && owner != sub.View.ID {
				sub.ShadowedNodeIDs = append(sub.ShadowedNodeIDs, n.ID)
			} else {
				owners[n.ID] = sub.View.ID
			}
		}
		sub.SourceRefs = sourceReferences(sub.RawNodes, sub.RawGroups)
	}
}

func (sub savedSubscription) ownedSourceNodes() []spec.Node {
	if len(sub.ShadowedNodeIDs) == 0 {
		return sub.RawNodes
	}
	shadowed := make(map[string]bool, len(sub.ShadowedNodeIDs))
	for _, id := range sub.ShadowedNodeIDs {
		shadowed[id] = true
	}
	return slices.DeleteFunc(slices.Clone(sub.RawNodes), func(n spec.Node) bool { return shadowed[n.ID] })
}
