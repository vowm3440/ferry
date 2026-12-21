package routing

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"ferry/internal/spec"
)

type ppxCompiler struct {
	source      spec.RunSpec
	bundle      PPXBundle
	proxies     map[string]*ppxElement
	chains      map[string]*ppxElement
	names       map[string]string
	redacts     []string
	sections    map[string]*ppxElement
	usedNodeIDs map[string]bool
	itemIndex   map[string]int
	validation  spec.RunSpec
	targets     map[string]string
	ambiguous   map[string]bool
}

func ParsePPXBundle(content string, source spec.RunSpec) (PPXBundle, error) {
	root, err := parsePPX(strings.TrimPrefix(content, "\ufeff"))
	if err != nil {
		return PPXBundle{}, err
	}
	c := newPPXCompiler(source)
	if err := c.readProfile(root); err != nil {
		return PPXBundle{}, err
	}
	c.redacts = ppxCredentials(root)
	c.readProxies()
	c.readChains()
	c.readRules()
	c.readOptions()
	c.finishProfile()
	return c.bundle, nil
}

func newPPXCompiler(source spec.RunSpec) *ppxCompiler {
	return &ppxCompiler{
		source:  source,
		bundle:  PPXBundle{Warnings: []string{}, Nodes: map[string]spec.Node{}, Chains: map[string][]spec.Node{}, Rules: map[string]spec.Rule{}},
		proxies: map[string]*ppxElement{}, chains: map[string]*ppxElement{}, names: map[string]string{}, usedNodeIDs: ppxExistingNodeIDs(source),
		itemIndex: map[string]int{}, targets: map[string]string{}, ambiguous: map[string]bool{},
	}
}

func (c *ppxCompiler) readProfile(root *ppxElement) error {
	sections := map[string]*ppxElement{}
	switch root.name {
	case "RuleList":
		if len(root.attrs) != 0 {
			return errors.New("PPX 规则列表无效")
		}
		sections[root.name] = root
	case "ProxifierProfile":
		if !validPPXProfileAttrs(root.attrs) || !ppxWhitespace(root.text.String()) {
			return errors.New("PPX 配置头无效或不受支持")
		}
		c.bundle.Profile.Version = root.attrs["version"]
		for _, child := range root.children {
			if !ppxWhitespace(child.text.String()) {
				return errors.New("PPX 配置结构无效")
			}
			if child.name != "ProxyList" && child.name != "ChainList" && child.name != "RuleList" && child.name != "Options" {
				c.bundle.Warnings = append(c.bundle.Warnings, "Additional PPX profile sections were not imported")
				continue
			}
			if _, exists := sections[child.name]; exists || len(child.attrs) != 0 {
				return errors.New("PPX 配置含重复或无效区段")
			}
			sections[child.name] = child
		}
	default:
		return errors.New("PPX 根节点无效")
	}
	c.bundle.Profile.Sections = []PPXSectionSummary{
		{ID: "proxies", ReasonCodes: []string{}}, {ID: "chains", ReasonCodes: []string{}},
		{ID: "rules", ReasonCodes: []string{}}, {ID: "options", ReasonCodes: []string{}},
	}
	c.sections = sections
	return c.validateSectionContent(sections)
}

func validPPXProfileAttrs(attrs map[string]string) bool {
	version := attrs["version"]
	if version != "101" && version != "102" {
		return false
	}
	for name, value := range attrs {
		switch name {
		case "version":
		case "platform":
			if value != "Windows" {
				return false
			}
		case "product_id", "product_minver", "product_maxver":
			if len(value) > 128 || strings.ContainsAny(value, "\r\n\x00") {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (c *ppxCompiler) validateSectionContent(sections map[string]*ppxElement) error {
	for _, pair := range []struct{ section, item string }{{"ProxyList", "Proxy"}, {"ChainList", "Chain"}, {"RuleList", "Rule"}} {
		if err := c.validatePPXList(sections[pair.section], pair.section, pair.item); err != nil {
			return err
		}
	}
	if list := sections["Options"]; list != nil {
		if len(list.attrs) != 0 || !ppxWhitespace(list.text.String()) {
			return errors.New("PPX Options section is invalid")
		}
		seen := map[string]bool{}
		for _, option := range list.children {
			if seen[option.name] {
				return errors.New("PPX Options contains duplicate items")
			}
			seen[option.name] = true
		}
	}
	return nil
}

func (c *ppxCompiler) validatePPXList(list *ppxElement, section, item string) error {
	if list == nil {
		return nil
	}
	if len(list.attrs) != 0 || !ppxWhitespace(list.text.String()) {
		return errors.New("PPX section is invalid")
	}
	seen := map[string]bool{}
	for _, child := range list.children {
		if child.name == "Comment" && section == "RuleList" {
			continue
		}
		if child.name != item {
			return errors.New("PPX section contains an unsupported object")
		}
		id := child.attrs["id"]
		if section != "RuleList" && (!ppxValidSourceID(id) || seen[id]) {
			return errors.New("PPX object ID is invalid or duplicated")
		}
		if id != "" {
			seen[id] = true
		}
		if section == "ProxyList" {
			c.proxies[id] = child
		} else if section == "ChainList" {
			c.chains[id] = child
		}
	}
	limit := spec.MaxRules
	if section != "RuleList" {
		limit = spec.MaxNodes
	}
	if len(list.children) > limit {
		return errors.New("PPX object count exceeds limit")
	}
	return nil
}

func ppxValidSourceID(value string) bool {
	if value == "" || len(value) > 18 {
		return false
	}
	_, err := strconv.ParseUint(value, 10, 64)
	return err == nil
}

func ppxExistingNodeIDs(source spec.RunSpec) map[string]bool {
	used := map[string]bool{}
	for _, node := range source.Nodes {
		used[node.ID] = true
	}
	for _, group := range source.Groups {
		used[group.ID] = true
	}
	return used
}

func (c *ppxCompiler) candidateNodeID(base string) string {
	id := base
	for suffix := 1; c.usedNodeIDs[id]; suffix++ {
		id = fmt.Sprintf("%s-%d", base, suffix)
	}
	c.usedNodeIDs[id] = true
	return id
}

func ppxWhitespace(value string) bool { return strings.TrimSpace(value) == "" }

func (c *ppxCompiler) readProxies() {
	for _, node := range ppxSectionItems(c.rootSection("ProxyList"), "Proxy") {
		id := node.attrs["id"]
		itemID := fmt.Sprintf("proxy:%s", id)
		c.addItem(PPXPreviewItem{ID: itemID, Section: "proxy", Name: c.proxyName(node), Summary: "Unsupported proxy", Status: "skipped", ReasonCode: "unsupported_protocol"})
		proxy, reason := c.parseProxy(id, node)
		if reason != "" {
			c.updateItem(itemID, func(item *PPXPreviewItem) { item.ReasonCode = reason })
			continue
		}
		c.bundle.Nodes[itemID] = proxy.node
		c.names[id] = itemID
		c.updateItem(itemID, func(item *PPXPreviewItem) {
			item.Status, item.Selected, item.ReasonCode = proxy.status, true, ""
			item.Summary, item.HasAuth = proxy.summary, proxy.hasAuth
		})
	}
}

func ppxSectionItems(section *ppxElement, name string) []*ppxElement {
	if section == nil {
		return nil
	}
	items := []*ppxElement{}
	for _, child := range section.children {
		if child.name == name {
			items = append(items, child)
		}
	}
	return items
}

func (c *ppxCompiler) rootSection(name string) *ppxElement {
	return c.sections[name]
}

func (c *ppxCompiler) proxyName(node *ppxElement) string {
	label := ppxChildText(node, "Label")
	if label != "" && len(label) <= 256 && !strings.ContainsAny(label, "\r\n\x00") {
		return c.redact(label)
	}
	return fmt.Sprintf("PPX-%s-%s", strings.ToUpper(node.attrs["type"]), node.attrs["id"])
}

func (c *ppxCompiler) addItem(item PPXPreviewItem) {
	c.itemIndex[item.ID] = len(c.bundle.Profile.Items)
	c.bundle.Profile.Items = append(c.bundle.Profile.Items, item)
}

func (c *ppxCompiler) updateItem(id string, update func(*PPXPreviewItem)) {
	if i, ok := c.itemIndex[id]; ok {
		update(&c.bundle.Profile.Items[i])
	}
}

func (c *ppxCompiler) redact(value string) string {
	for _, secret := range c.redacts {
		if secret != "" {
			value = strings.ReplaceAll(value, secret, "[redacted]")
		}
	}
	return value
}

func ppxChildText(parent *ppxElement, name string) string {
	for _, child := range parent.children {
		if child.name == name {
			return strings.TrimSpace(child.text.String())
		}
	}
	return ""
}

func ppxCredentials(root *ppxElement) []string {
	secrets := []string{}
	var visit func(*ppxElement, bool)
	visit = func(node *ppxElement, inAuth bool) {
		inAuth = inAuth || node.name == "Authentication"
		if inAuth && (node.name == "Username" || node.name == "Password") {
			secrets = append(secrets, strings.TrimSpace(node.text.String()))
		}
		for _, child := range node.children {
			visit(child, inAuth)
		}
	}
	visit(root, false)
	return secrets
}
