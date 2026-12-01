package app

import (
	"slices"

	"ferry/internal/spec"
)

// buildNodeMigrationMap maps replaced subscription node IDs to their newly
// imported counterparts sharing the same unique Tag, and carries over user-set
// manual Detour chains from old nodes to updated nodes.
type carriedNodeMeta struct {
	detour string
	alias  string
}

func buildNodeMigrationMap(oldNodes []spec.Node, oldSubNodeIDs []string, fresh []spec.Node) (map[string]string, map[string]carriedNodeMeta) {
	oldTagByID := map[string]string{}
	oldMetaByID := map[string]carriedNodeMeta{}
	for _, n := range oldNodes {
		if slices.Contains(oldSubNodeIDs, n.ID) {
			oldTagByID[n.ID] = n.Tag
			if n.Detour != "" || n.Alias != "" {
				oldMetaByID[n.ID] = carriedNodeMeta{detour: n.Detour, alias: n.Alias}
			}
		}
	}
	newIDByTag := map[string]string{}
	ambiguous := map[string]bool{}
	for _, n := range fresh {
		if _, dup := newIDByTag[n.Tag]; dup {
			ambiguous[n.Tag] = true
			continue
		}
		newIDByTag[n.Tag] = n.ID
	}
	idMap := map[string]string{}
	carried := map[string]carriedNodeMeta{}
	for oldID, tag := range oldTagByID {
		if ambiguous[tag] {
			continue
		}
		if newID, ok := newIDByTag[tag]; ok {
			idMap[oldID] = newID
			if m := oldMetaByID[oldID]; m.detour != "" || m.alias != "" {
				carried[newID] = m
			}
		}
	}
	return idMap, carried
}

func migrateSubscriptionRefs(next *savedSession, oldSubNodeIDs []string, fresh []spec.Node, idMap map[string]string, carried map[string]carriedNodeMeta) {
	validNodeIDs := map[string]bool{}
	for i := range next.Config.Nodes {
		n := &next.Config.Nodes[i]
		validNodeIDs[n.ID] = true
		if m, ok := carried[n.ID]; ok {
			if m.detour != "" && n.Detour == "" {
				n.Detour = m.detour
			}
			if m.alias != "" && n.Alias == "" {
				n.Alias = m.alias
			}
		}
		if mapped, ok := idMap[n.Detour]; ok {
			n.Detour = mapped
		}
	}
	migrateCustomGroups(&next.Config, idMap, validNodeIDs)
	migrateRulesAndInbounds(&next.Config, idMap)
	migrateScenesAndSelection(next, oldSubNodeIDs, idMap, validNodeIDs)
}

func migrateCustomGroups(cfg *spec.RunSpec, idMap map[string]string, validNodes map[string]bool) {
	groupIDs := map[string]bool{}
	for _, g := range cfg.Groups {
		groupIDs[g.ID] = true
	}
	for i := range cfg.Groups {
		g := &cfg.Groups[i]
		seen := map[string]bool{}
		updated := make([]string, 0, len(g.Members))
		for _, m := range g.Members {
			if mapped, ok := idMap[m]; ok {
				m = mapped
			}
			if m == "__direct" || m == "__block" || validNodes[m] || groupIDs[m] {
				if !seen[m] {
					seen[m] = true
					updated = append(updated, m)
				}
			}
		}
		if len(updated) > 0 {
			g.Members = updated
		}
	}
}

func migrateRulesAndInbounds(cfg *spec.RunSpec, idMap map[string]string) {
	for i := range cfg.Rules {
		if mapped, ok := idMap[cfg.Rules[i].TargetID]; ok {
			cfg.Rules[i].TargetID = mapped
		}
	}
	for i := range cfg.Inbound.ExtraInbounds {
		if mapped, ok := idMap[cfg.Inbound.ExtraInbounds[i].Target]; ok {
			cfg.Inbound.ExtraInbounds[i].Target = mapped
		}
	}
}

func migrateScenesAndSelection(next *savedSession, oldSubNodeIDs []string, idMap map[string]string, validNodes map[string]bool) {
	for i := range next.Settings.Scenes {
		if mapped, ok := idMap[next.Settings.Scenes[i].PrimaryOutbound]; ok {
			next.Settings.Scenes[i].PrimaryOutbound = mapped
		}
	}
	for _, oldID := range oldSubNodeIDs {
		wasFav := next.Favorites[oldID]
		if !validNodes[oldID] {
			delete(next.Favorites, oldID)
		}
		if wasFav {
			if newID, ok := idMap[oldID]; ok {
				next.Favorites[newID] = true
			}
		}
	}
	migratedSel := map[string]string{}
	for groupID, target := range next.Selected {
		if mapped, ok := idMap[target]; ok {
			target = mapped
		}
		if validNodes[target] || slices.ContainsFunc(next.Config.Groups, func(g spec.Group) bool { return g.ID == target }) {
			migratedSel[groupID] = target
		}
	}
	next.Selected = migratedSel
}
