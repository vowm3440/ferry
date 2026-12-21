package routing

import "slices"

func (c *ppxCompiler) readOptions() {
	section := c.rootSection("Options")
	if section == nil {
		return
	}
	for _, option := range section.children {
		c.addItem(PPXPreviewItem{
			ID: "option:" + c.redact(option.name), Section: "option", Name: c.redact(option.name),
			Status: "skipped", ReasonCode: "system_option_skipped", Summary: "System option not imported",
		})
	}
}

func (c *ppxCompiler) finishProfile() {
	sections := map[string]*PPXSectionSummary{}
	for i := range c.bundle.Profile.Sections {
		sections[c.bundle.Profile.Sections[i].ID] = &c.bundle.Profile.Sections[i]
	}
	for _, item := range c.bundle.Profile.Items {
		section := ppxSectionID(item.Section)
		summary := sections[section]
		summary.Total++
		switch item.Status {
		case "preserved":
			summary.Preserved++
			c.bundle.Profile.Summary.Preserved++
		case "adapted":
			summary.Adapted++
			c.bundle.Profile.Summary.Adapted++
		default:
			summary.Skipped++
			c.bundle.Profile.Summary.Skipped++
		}
		if item.ReasonCode != "" && !slices.Contains(summary.ReasonCodes, item.ReasonCode) {
			summary.ReasonCodes = append(summary.ReasonCodes, item.ReasonCode)
		}
		if item.Selected {
			c.countImportable(item)
		}
		if item.Status == "skipped" || item.ReasonCode == "catch_all_adapted" {
			c.bundle.Warnings = append(c.bundle.Warnings, "PPX "+item.ID+" ("+item.ReasonCode+")")
		}
	}
	c.bundle.Profile.Summary.Total = c.bundle.Profile.Summary.Preserved + c.bundle.Profile.Summary.Adapted + c.bundle.Profile.Summary.Skipped
	for i := range c.bundle.Profile.Sections {
		section := &c.bundle.Profile.Sections[i]
		section.Status = ppxSectionStatus(*section)
	}
}

func (c *ppxCompiler) countImportable(item PPXPreviewItem) {
	switch item.Section {
	case "proxy":
		c.bundle.Profile.Summary.ImportableNodes++
	case "chain":
		c.bundle.Profile.Summary.ImportableChains++
		c.bundle.Profile.Summary.ImportableNodes += len(c.bundle.Chains[item.ID])
	case "rule":
		c.bundle.Profile.Summary.ImportableRules++
	}
}

func ppxSectionID(section string) string {
	switch section {
	case "proxy":
		return "proxies"
	case "chain":
		return "chains"
	case "rule":
		return "rules"
	default:
		return "options"
	}
}

func ppxSectionStatus(summary PPXSectionSummary) string {
	if summary.Total == 0 {
		if summary.ID == "options" {
			return "skipped"
		}
		return "preserved"
	}
	if summary.Skipped == summary.Total {
		return "skipped"
	}
	if summary.Skipped > 0 || summary.Preserved > 0 && summary.Adapted > 0 {
		return "partial"
	}
	if summary.Adapted > 0 {
		return "adapted"
	}
	return "preserved"
}
