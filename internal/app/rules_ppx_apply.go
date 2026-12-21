package app

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"ferry/internal/routing"
	"ferry/internal/spec"
)

func applyPPXSelection(state *savedSession, bundle routing.PPXBundle, selected map[string]bool) (PPXCommitResult, error) {
	used := ppxConfigIDs(state.Config)
	counters := map[string]int{}
	nodes, proxyIDs, chainIDs, err := ppxSelectedNodes(bundle, selected, used, counters)
	if err != nil {
		return PPXCommitResult{}, err
	}
	if len(nodes) > spec.MaxNodes-len(state.Config.Nodes) {
		return PPXCommitResult{}, errors.New("PPX import exceeds node limit")
	}
	state.Config.Nodes = append(state.Config.Nodes, nodes...)
	if err := ppxSelectedRules(state, bundle, selected, used, counters, proxyIDs, chainIDs); err != nil {
		return PPXCommitResult{}, err
	}
	if err := state.Config.Validate(); err != nil {
		return PPXCommitResult{}, err
	}
	return PPXCommitResult{
		AddedNodes:  len(nodes),
		AddedChains: countSelected(bundle.Profile.Items, selected, "chain"),
		AddedRules:  countSelected(bundle.Profile.Items, selected, "rule"),
	}, nil
}

func ppxSelectedNodes(bundle routing.PPXBundle, selected map[string]bool, used map[string]bool, counters map[string]int) ([]spec.Node, map[string]string, map[string]string, error) {
	nodes, proxyIDs, chainIDs := []spec.Node{}, map[string]string{}, map[string]string{}
	for _, item := range bundle.Profile.Items {
		if !selected[item.ID] {
			continue
		}
		switch item.Section {
		case "proxy":
			node, ok := bundle.Nodes[item.ID]
			if !ok {
				return nil, nil, nil, errors.New("PPX proxy candidate missing")
			}
			node.ID = ppxFreshID(used, counters, "ppx-node")
			used[node.ID] = true
			proxyIDs[item.ID] = node.ID
			nodes = append(nodes, node)
		case "chain":
			chain, ok := bundle.Chains[item.ID]
			if !ok || len(chain) == 0 {
				return nil, nil, nil, errors.New("PPX chain candidate missing")
			}
			mapping := map[string]string{}
			for _, source := range chain {
				clone := source
				clone.ID = ppxFreshID(used, counters, "ppx-chain")
				used[clone.ID] = true
				if clone.Detour != "" {
					clone.Detour = mapping[clone.Detour]
				}
				mapping[source.ID] = clone.ID
				nodes = append(nodes, clone)
			}
			chainIDs[item.ID] = mapping[chain[len(chain)-1].ID]
		}
	}
	return nodes, proxyIDs, chainIDs, nil
}

func ppxSelectedRules(state *savedSession, bundle routing.PPXBundle, selected map[string]bool, used map[string]bool, counters map[string]int, proxyIDs, chainIDs map[string]string) error {
	rules := normalizeRules(state.Config.Rules)
	added := make([]spec.Rule, 0, countSelected(bundle.Profile.Items, selected, "rule"))
	for _, item := range bundle.Profile.Items {
		if !selected[item.ID] || item.Section != "rule" {
			continue
		}
		rule, ok := bundle.Rules[item.ID]
		if !ok {
			return errors.New("PPX rule candidate missing")
		}
		rule.ID = ppxFreshID(used, counters, "ppx-rule")
		used[rule.ID] = true
		if dep := firstDependency(item, "chain:"); dep != "" {
			rule.TargetID = chainIDs[dep]
		}
		if dep := firstDependency(item, "proxy:"); dep != "" {
			rule.TargetID = proxyIDs[dep]
		}
		if rule.Action == "proxy" && rule.TargetID == "" {
			return errors.New("PPX rule target cannot be rewritten")
		}
		added = append(added, rule)
	}
	state.Config.Rules = slices.Insert(rules, len(rules)-1, added...)
	return nil
}

func ppxConfigIDs(config spec.RunSpec) map[string]bool {
	used := map[string]bool{}
	for _, node := range config.Nodes {
		used[node.ID] = true
	}
	for _, group := range config.Groups {
		used[group.ID] = true
	}
	for _, rule := range config.Rules {
		used[rule.ID] = true
	}
	return used
}

func ppxFreshID(used map[string]bool, counters map[string]int, prefix string) string {
	for i := counters[prefix] + 1; ; i++ {
		id := prefix + "-" + strconv.FormatInt(int64(i), 36)
		if !used[id] {
			counters[prefix] = i
			return id
		}
	}
}

func firstDependency(item routing.PPXPreviewItem, prefix string) string {
	for _, dependency := range item.DependsOn {
		if strings.HasPrefix(dependency, prefix) {
			return dependency
		}
	}
	return ""
}

func countSelected(items []routing.PPXPreviewItem, selected map[string]bool, section string) int {
	count := 0
	for _, item := range items {
		if selected[item.ID] && item.Section == section {
			count++
		}
	}
	return count
}
