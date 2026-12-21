package routing

import (
	"fmt"
	"strings"

	"ferry/internal/spec"
)

func (c *ppxCompiler) readRules() {
	c.prepareRuleValidation()
	ruleIndex, commentIndex := 0, 0
	section := c.rootSection("RuleList")
	if section == nil {
		return
	}
	for _, source := range section.children {
		if source.name == "Comment" {
			commentIndex++
			c.addItem(PPXPreviewItem{ID: fmt.Sprintf("comment:%d", commentIndex), Section: "rule", Name: "Comment", Status: "skipped", ReasonCode: "comment_ignored", Summary: "Independent comment ignored"})
			continue
		}
		ruleIndex++
		itemID := fmt.Sprintf("rule:%d", ruleIndex)
		name := c.ruleName(source, ruleIndex)
		c.addItem(PPXPreviewItem{ID: itemID, Section: "rule", Name: name, Status: "skipped", ReasonCode: "unsupported_rule_semantics", Summary: "Unsupported rule"})
		rule, dependencies, reason := c.parseRule(source, ruleIndex)
		if reason != "" {
			c.updateItem(itemID, func(item *PPXPreviewItem) { item.ReasonCode = reason })
			continue
		}
		c.bundle.Rules[itemID] = rule
		c.updateItem(itemID, func(item *PPXPreviewItem) {
			item.Status, item.Selected, item.ReasonCode = "preserved", true, ""
			item.DependsOn, item.Summary = dependencies, ppxRuleSummary(rule)
		})
		if rule.Enabled && (strings.EqualFold(strings.TrimSpace(rule.Name), "Default") || ppxCatchAll(rule)) {
			rule.Apps, rule.Hosts, rule.Ports = []string{}, []string{}, []string{}
			c.bundle.Rules[itemID] = rule
			c.updateItem(itemID, func(item *PPXPreviewItem) {
				item.Status, item.ReasonCode, item.Summary = "adapted", "catch_all_adapted", ppxRuleSummary(rule)
			})
		}
	}
}

func (c *ppxCompiler) ruleName(source *ppxElement, index int) string {
	name := ppxChildText(source, "Name")
	if name == "" || len(name) > 256 {
		return fmt.Sprintf("PPX rule %d", index)
	}
	return c.redact(name)
}

func (c *ppxCompiler) parseRule(source *ppxElement, index int) (spec.Rule, []string, string) {
	rule := importBaseRule()
	rule.ID, rule.Name = fmt.Sprintf("ppx-rule-%d", index), c.ruleName(source, index)
	for key, value := range source.attrs {
		if key != "enabled" || value != "true" && value != "false" {
			return spec.Rule{}, nil, "unsupported_rule_semantics"
		}
		rule.Enabled = value == "true"
	}
	seen := map[string]bool{}
	dependencies := []string{}
	for _, child := range source.children {
		if seen[child.name] {
			return spec.Rule{}, nil, "unsupported_rule_semantics"
		}
		seen[child.name] = true
		reason := c.parseRuleField(child, &rule, &dependencies)
		if reason != "" {
			return spec.Rule{}, nil, reason
		}
	}
	if !seen["Action"] {
		return spec.Rule{}, nil, "unsupported_rule_semantics"
	}
	if err := c.validateRule(rule); err != nil {
		return spec.Rule{}, nil, "unsupported_rule_semantics"
	}
	return rule, dependencies, ""
}

func (c *ppxCompiler) parseRuleField(node *ppxElement, rule *spec.Rule, dependencies *[]string) string {
	value := strings.TrimSpace(node.text.String())
	if node.name == "Action" {
		return c.parseRuleAction(node, value, rule, dependencies)
	}
	if len(node.attrs) != 0 || len(node.children) != 0 {
		return "unsupported_rule_semantics"
	}
	switch node.name {
	case "Name":
		if value != "" && len(value) <= 256 {
			rule.Name = c.redact(value)
		}
	case "Comment":
	case "Applications":
		rule.Apps = ppxValues(value)
	case "Targets":
		rule.Hosts = ppxValues(value)
	case "Ports":
		rule.Ports = ppxValues(value)
	default:
		return "unsupported_rule_semantics"
	}
	return ""
}

func (c *ppxCompiler) parseRuleAction(node *ppxElement, value string, rule *spec.Rule, dependencies *[]string) string {
	if len(node.attrs) != 1 || node.attrs["type"] == "" || len(node.children) != 0 {
		return "unsupported_rule_semantics"
	}
	switch node.attrs["type"] {
	case "Direct", "Block":
		if value != "" {
			return "unsupported_rule_semantics"
		}
		rule.Action = strings.ToLower(node.attrs["type"])
		return ""
	case "Proxy":
		return c.resolveProxyAction(value, rule, dependencies)
	case "Chain":
		return c.resolveChainAction(value, rule, dependencies)
	default:
		return "unsupported_rule_semantics"
	}
}

func (c *ppxCompiler) resolveProxyAction(value string, rule *spec.Rule, dependencies *[]string) string {
	if ppxValidSourceID(value) {
		if itemID, ok := c.names[value]; ok {
			rule.Action, rule.TargetID = "proxy", c.bundle.Nodes[itemID].ID
			*dependencies = append(*dependencies, itemID)
			return ""
		}
		if _, listed := c.proxies[value]; listed {
			return "unresolved_action_target"
		}
	}
	if target, ok := c.targets[value]; ok && !c.ambiguous[value] {
		rule.Action, rule.TargetID = "proxy", target
		return ""
	}
	return "unresolved_action_target"
}

func (c *ppxCompiler) resolveChainAction(value string, rule *spec.Rule, dependencies *[]string) string {
	if !ppxValidSourceID(value) {
		return "unresolved_action_target"
	}
	itemID := "chain:" + value
	chain, ok := c.bundle.Chains[itemID]
	if !ok || len(chain) == 0 {
		return "unresolved_action_target"
	}
	rule.Action, rule.TargetID = "proxy", chain[len(chain)-1].ID
	*dependencies = append(*dependencies, itemID)
	return ""
}

func (c *ppxCompiler) prepareRuleValidation() {
	c.validation = c.source.Clone()
	for _, node := range c.bundle.Nodes {
		c.validation.Nodes = append(c.validation.Nodes, node)
	}
	for _, nodes := range c.bundle.Chains {
		c.validation.Nodes = append(c.validation.Nodes, nodes...)
	}
	for _, node := range c.source.Nodes {
		c.addTarget(node.ID, node.ID)
		c.addTarget(node.Tag, node.ID)
	}
	for _, group := range c.source.Groups {
		c.addTarget(group.ID, group.ID)
		c.addTarget(group.Name, group.ID)
	}
}

func (c *ppxCompiler) addTarget(name, id string) {
	if name == "" || c.ambiguous[name] {
		return
	}
	if previous, ok := c.targets[name]; ok && previous != id {
		delete(c.targets, name)
		c.ambiguous[name] = true
		return
	}
	c.targets[name] = id
}

func (c *ppxCompiler) validateRule(rule spec.Rule) error {
	return c.validation.ValidateRule(rule)
}

func ppxCatchAll(rule spec.Rule) bool {
	return rule.Enabled && len(rule.Apps)+len(rule.Hosts)+len(rule.Ports) == 0
}

func ppxRuleSummary(rule spec.Rule) string {
	return strings.ToUpper(rule.Action) + " rule"
}
