package routing

import (
	"fmt"
	"slices"
	"strings"

	"ferry/internal/spec"
)

type ppxChainResult struct {
	nodes      []spec.Node
	proxyItems []string
	reason     string
}

func (c *ppxCompiler) readChains() {
	for index, source := range ppxSectionItems(c.rootSection("ChainList"), "Chain") {
		id := source.attrs["id"]
		itemID := "chain:" + id
		name := c.chainName(source, index+1)
		c.addItem(PPXPreviewItem{ID: itemID, Section: "chain", Name: name, Summary: "Simple chain", Status: "skipped", ReasonCode: "chain_cycle_or_missing_hop"})
		result := c.parseChain(id, source)
		if result.reason != "" {
			c.updateItem(itemID, func(item *PPXPreviewItem) { item.ReasonCode = result.reason })
			continue
		}
		c.bundle.Chains[itemID] = result.nodes
		deps := append([]string{}, result.proxyItems...)
		c.updateItem(itemID, func(item *PPXPreviewItem) {
			item.Status, item.Selected, item.ReasonCode = "adapted", true, ""
			item.DependsOn = deps
			item.Summary = fmt.Sprintf("Simple chain (%d hops)", len(result.nodes))
		})
	}
}

func (c *ppxCompiler) chainName(node *ppxElement, index int) string {
	label := ppxChildText(node, "Label")
	if label == "" {
		label = ppxChildText(node, "Name")
	}
	if label != "" && len(label) <= 256 {
		return c.redact(label)
	}
	return fmt.Sprintf("PPX chain %d", index)
}

func (c *ppxCompiler) parseChain(id string, source *ppxElement) ppxChainResult {
	if !ppxWhitespace(source.text.String()) {
		return ppxChainResult{reason: "chain_cycle_or_missing_hop"}
	}
	kind := source.attrs["type"]
	if kind != "simple" {
		return ppxChainResult{reason: "unsupported_chain_type"}
	}
	if !ppxChainAttrs(source.attrs) {
		return ppxChainResult{reason: "chain_cycle_or_missing_hop"}
	}
	refs, reason := ppxChainRefs(source)
	if reason != "" {
		return ppxChainResult{reason: reason}
	}
	if len(refs) == 0 {
		return ppxChainResult{reason: "chain_cycle_or_missing_hop"}
	}
	if len(refs) > spec.MaxDetourHops {
		return ppxChainResult{reason: "chain_too_deep"}
	}
	return c.cloneChain(id, refs)
}

func ppxChainAttrs(attrs map[string]string) bool {
	if len(attrs) != 2 || attrs["id"] == "" || attrs["type"] == "" {
		return false
	}
	return true
}

func ppxChainRefs(source *ppxElement) ([]string, string) {
	refs, seen := []string{}, map[string]bool{}
	for _, child := range source.children {
		switch child.name {
		case "Label":
			if seen["Label"] || !ppxLeaf(child) {
				return nil, "chain_cycle_or_missing_hop"
			}
			seen["Label"] = true
		case "Name":
			if seen["Name"] || !ppxLeaf(child) {
				return nil, "chain_cycle_or_missing_hop"
			}
			seen["Name"] = true
		case "Proxy":
			if len(child.attrs) > 1 || len(child.children) != 0 {
				return nil, "chain_cycle_or_missing_hop"
			}
			for key, value := range child.attrs {
				if key != "enabled" || value != "true" && value != "false" {
					return nil, "chain_cycle_or_missing_hop"
				}
			}
			if child.attrs["enabled"] == "false" {
				continue
			}
			ref := strings.TrimSpace(child.text.String())
			if !ppxValidSourceID(ref) || seen["Proxy:"+ref] {
				return nil, "chain_cycle_or_missing_hop"
			}
			seen["Proxy:"+ref] = true
			refs = append(refs, ref)
		default:
			return nil, "chain_cycle_or_missing_hop"
		}
	}
	return refs, ""
}

func (c *ppxCompiler) cloneChain(id string, refs []string) ppxChainResult {
	nodes := make([]spec.Node, 0, len(refs))
	deps := make([]string, 0, len(refs))
	for hop, ref := range refs {
		itemID := c.names[ref]
		base, ok := c.bundle.Nodes[itemID]
		if !ok {
			return ppxChainResult{reason: "chain_cycle_or_missing_hop"}
		}
		clone := base
		clone.ID = c.candidateNodeID(fmt.Sprintf("ppx-c-%s-%d", id, hop+1))
		clone.Outbound = slices.Clone(base.Outbound)
		if hop > 0 {
			clone.Detour = nodes[hop-1].ID
		}
		nodes = append(nodes, clone)
		deps = append(deps, itemID)
	}
	if spec.ValidateSourceObjects(nodes, nil, nil) != nil {
		return ppxChainResult{reason: "chain_cycle_or_missing_hop"}
	}
	return ppxChainResult{nodes: nodes, proxyItems: deps}
}
