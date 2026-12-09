package app

import (
	"bytes"
	"slices"

	"ferry/internal/spec"
)

func sourceNodesByID(subs []savedSubscription) map[string]spec.Node {
	raw := map[string]spec.Node{}
	for _, sub := range subs {
		for _, n := range sub.ownedSourceNodes() {
			raw[n.ID] = n
		}
	}
	return raw
}

// The source already carries credentials. Store only the position and ID if
// the full declared node can be reconstructed byte-for-byte from that source.
func compactHiddenNode(index int, n spec.Node, raw map[string]spec.Node) hiddenNode {
	if source, ok := raw[n.ID]; ok && n.Tag == source.Tag && n.Alias == source.Alias &&
		n.Detour == source.Detour && bytes.Equal(n.Outbound, source.Outbound) {
		return hiddenNode{Index: index, SourceID: n.ID}
	}
	return hiddenNode{Index: index, Node: n}
}

func expandHiddenNodes(state *savedSession, hidden []hiddenNode) bool {
	if len(hidden) == 0 {
		return true
	}
	active := state.Config.Nodes
	nodes := make([]spec.Node, 0, len(active)+len(hidden))
	raw := sourceNodesByID(state.Subs)
	next := 0
	for _, h := range hidden {
		count := h.Index - len(nodes)
		if count < 0 || count > len(active)-next {
			return false
		}
		nodes = append(nodes, active[next:next+count]...)
		next += count
		n := h.Node
		if h.SourceID != "" {
			if n.ID != "" || n.Tag != "" || n.Alias != "" || n.Detour != "" || n.Outbound != nil {
				return false
			}
			var ok bool
			if n, ok = raw[h.SourceID]; !ok {
				return false
			}
			n.Outbound = slices.Clone(n.Outbound)
		}
		nodes = append(nodes, n)
	}
	state.Config.Nodes = append(nodes, active[next:]...)
	return true
}
