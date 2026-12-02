package app

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"ferry/internal/convert"
	"ferry/internal/spec"
)

// SubFilter defines optional regex-based node filtering and renaming rules
// applied during subscription import, update, or filter changes.
type SubFilter struct {
	ExcludeRegex  string `json:"excludeRegex,omitempty"`
	IncludeRegex  string `json:"includeRegex,omitempty"`
	RenamePrefix  string `json:"renamePrefix,omitempty"`
	RenameFind    string `json:"renameFind,omitempty"`
	RenameReplace string `json:"renameReplace,omitempty"`
}

func (f SubFilter) isEmpty() bool {
	return f.ExcludeRegex == "" && f.IncludeRegex == "" && f.RenamePrefix == "" && f.RenameFind == "" && f.RenameReplace == ""
}

func normalizeSubFilter(f SubFilter) SubFilter {
	f.ExcludeRegex = strings.TrimSpace(f.ExcludeRegex)
	f.IncludeRegex = strings.TrimSpace(f.IncludeRegex)
	f.RenameFind = strings.TrimSpace(f.RenameFind)
	return f
}

func validateSubFilter(f SubFilter) error {
	for _, pat := range []string{f.ExcludeRegex, f.IncludeRegex, f.RenameFind} {
		if pat == "" {
			continue
		}
		if len(pat) > 256 || strings.ContainsFunc(pat, unicode.IsControl) {
			return errors.New("订阅过滤/替换正则表达式过长或含非法字符")
		}
		if _, err := regexp.Compile(pat); err != nil {
			return errors.New("订阅过滤/替换正则表达式语法无效")
		}
	}
	for _, text := range []string{f.RenamePrefix, f.RenameReplace} {
		if len(text) > 64 || strings.ContainsFunc(text, unicode.IsControl) {
			return errors.New("节点重命名前缀或替换文本无效")
		}
	}
	return nil
}

func applySubFilter(nodes []spec.Node, f SubFilter) ([]spec.Node, []convert.Skipped, error) {
	f = normalizeSubFilter(f)
	if f.isEmpty() {
		return nodes, nil, nil
	}
	if err := validateSubFilter(f); err != nil {
		return nil, nil, err
	}
	var incRe, excRe, findRe *regexp.Regexp
	if f.IncludeRegex != "" {
		incRe, _ = regexp.Compile(f.IncludeRegex)
	}
	if f.ExcludeRegex != "" {
		excRe, _ = regexp.Compile(f.ExcludeRegex)
	}
	if f.RenameFind != "" {
		findRe, _ = regexp.Compile(f.RenameFind)
	}
	kept := make([]spec.Node, 0, len(nodes))
	var skipped []convert.Skipped
	for _, node := range nodes {
		if excRe != nil && excRe.MatchString(node.Tag) {
			skipped = append(skipped, convert.Skipped{Reason: "已按排除规则过滤：" + node.Tag})
			continue
		}
		if incRe != nil && !incRe.MatchString(node.Tag) {
			skipped = append(skipped, convert.Skipped{Reason: "未命中保留规则已过滤：" + node.Tag})
			continue
		}
		node.Tag = renameFilteredTag(node.Tag, f.RenamePrefix, findRe, f.RenameReplace)
		kept = append(kept, node)
	}
	return kept, skipped, nil
}

func renameFilteredTag(tag, prefix string, findRe *regexp.Regexp, repl string) string {
	out := tag
	if findRe != nil {
		out = findRe.ReplaceAllString(out, repl)
	}
	if prefix != "" && !strings.HasPrefix(out, prefix) {
		out = prefix + out
	}
	out = strings.TrimSpace(out)
	if out == "" || len(out) > 256 || strings.ContainsFunc(out, unicode.IsControl) {
		return tag
	}
	return out
}

// SetFilter saves a subscription's node cleaning pipeline and recomputes
// active nodes losslessly from the subscription's raw node snapshot.
func (s *Subs) SetFilter(ctx context.Context, id string, filter SubFilter) error {
	filter = normalizeSubFilter(filter)
	if err := validateSubFilter(filter); err != nil {
		return err
	}
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	next := s.session.snapshot()
	idx := savedSubIndex(next, id)
	if idx < 0 {
		return errors.New("订阅不存在")
	}
	sub := next.Subs[idx]
	ownedSet, owned, others := splitOwnedNodes(next.Config.Nodes, sub.NodeIDs)
	rawSource := sub.RawNodes
	if len(rawSource) == 0 {
		rawSource = cloneSpecNodes(owned)
	}
	kept, skipped, err := applySubFilter(rawSource, filter)
	if err != nil {
		return err
	}
	kept = carryAndDedupFilteredNodes(kept, owned, others)
	if len(kept) == 0 && len(rawSource) > 0 {
		return errors.New("过滤规则已排除该订阅的全部节点，请放宽条件")
	}
	sub.Filter, sub.View.Filter = filter, filter
	sub.RawNodes = cloneSpecNodes(rawSource)
	sub.NodeIDs, sub.View.NodeCount, sub.View.Skipped = nodeIDs(kept), len(kept), skipped
	next.Config.Nodes = append(others, kept...)
	next.Subs[idx] = sub
	syncDynamicGroups(&next)
	pruneRemovedNodeRefs(&next, ownedSet, kept)
	if err := validateImportedConfig(next.Config); err != nil {
		return err
	}
	next.Selected = filterValidSelections(next.Config, next.Selected)
	return s.session.reconfigure(ctx, next)
}

func splitOwnedNodes(all []spec.Node, ownedIDs []string) (map[string]bool, []spec.Node, []spec.Node) {
	ownedSet := make(map[string]bool, len(ownedIDs))
	for _, nid := range ownedIDs {
		ownedSet[nid] = true
	}
	var owned, others []spec.Node
	for _, n := range all {
		if ownedSet[n.ID] {
			owned = append(owned, n)
		} else {
			others = append(others, n)
		}
	}
	return ownedSet, owned, others
}

func carryAndDedupFilteredNodes(kept, owned, others []spec.Node) []spec.Node {
	metaByID := make(map[string]carriedNodeMeta, len(owned))
	for _, n := range owned {
		if n.Alias != "" || n.Detour != "" {
			metaByID[n.ID] = carriedNodeMeta{detour: n.Detour, alias: n.Alias}
		}
	}
	otherIDs := make(map[string]bool, len(others))
	for _, n := range others {
		otherIDs[n.ID] = true
	}
	out := make([]spec.Node, 0, len(kept))
	for _, n := range kept {
		if otherIDs[n.ID] {
			continue
		}
		if m, ok := metaByID[n.ID]; ok {
			n.Alias, n.Detour = m.alias, m.detour
		}
		out = append(out, n)
	}
	return out
}

func pruneRemovedNodeRefs(state *savedSession, oldOwned map[string]bool, kept []spec.Node) {
	keptSet := map[string]bool{}
	for _, n := range kept {
		keptSet[n.ID] = true
	}
	removed := map[string]bool{}
	for id := range oldOwned {
		if !keptSet[id] {
			removed[id] = true
			delete(state.Favorites, id)
		}
	}
	if len(removed) == 0 {
		return
	}
	pruneRemovedGroupMembers(&state.Config, removed)
	healDanglingNodeRefs(state, removed)
}

func pruneRemovedGroupMembers(cfg *spec.RunSpec, removed map[string]bool) {
	for i := range cfg.Groups {
		g := &cfg.Groups[i]
		filtered := slices.DeleteFunc(slices.Clone(g.Members), func(m string) bool { return removed[m] })
		if len(filtered) == 0 {
			filtered = []string{"__direct"}
		}
		g.Members = filtered
	}
}

func healDanglingNodeRefs(state *savedSession, removed map[string]bool) []string {
	var warnings []string
	for i := range state.Config.Nodes {
		if removed[state.Config.Nodes[i].Detour] {
			state.Config.Nodes[i].Detour = ""
			warnings = append(warnings, "部分节点的前置中转已下线或被过滤，已自动清空失效前置引用")
		}
	}
	for i := range state.Config.Rules {
		if removed[state.Config.Rules[i].TargetID] {
			state.Config.Rules[i].TargetID = "proxy"
			warnings = append(warnings, "部分路由规则指向的旧订阅节点已下线，已自动回退为默认代理")
		}
	}
	for i := range state.Config.Inbound.ExtraInbounds {
		if removed[state.Config.Inbound.ExtraInbounds[i].Target] {
			state.Config.Inbound.ExtraInbounds[i].Target = "direct"
			warnings = append(warnings, "部分额外入站绑定的旧订阅节点已下线，已自动回退为直连")
		}
	}
	for i := range state.Settings.Scenes {
		if removed[state.Settings.Scenes[i].PrimaryOutbound] {
			state.Settings.Scenes[i].PrimaryOutbound = ""
		}
	}
	return warnings
}
