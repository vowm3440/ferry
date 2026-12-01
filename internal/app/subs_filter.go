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

// SetFilter saves a subscription's node cleaning pipeline and immediately
// applies it to the subscription's currently owned nodes.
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
	sub.Filter = filter
	sub.View.Filter = filter
	ownedSet := map[string]bool{}
	for _, nid := range sub.NodeIDs {
		ownedSet[nid] = true
	}
	var owned, others []spec.Node
	for _, n := range next.Config.Nodes {
		if ownedSet[n.ID] {
			owned = append(owned, n)
		} else {
			others = append(others, n)
		}
	}
	kept, skipped, err := applySubFilter(owned, filter)
	if err != nil {
		return err
	}
	if len(kept) == 0 && len(owned) > 0 {
		return errors.New("过滤规则已排除该订阅的全部节点，请放宽条件")
	}
	next.Config.Nodes = append(others, kept...)
	sub.NodeIDs = nodeIDs(kept)
	sub.View.NodeCount = len(kept)
	sub.View.Skipped = skipped
	next.Subs[idx] = sub
	syncDynamicGroups(&next)
	pruneRemovedNodeRefs(&next, ownedSet, kept)
	if err := validateImportedConfig(next.Config); err != nil {
		return err
	}
	next.Selected = filterValidSelections(next.Config, next.Selected)
	return s.session.reconfigure(ctx, next)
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
	for i := range state.Config.Groups {
		g := &state.Config.Groups[i]
		filtered := slices.DeleteFunc(slices.Clone(g.Members), func(m string) bool { return removed[m] })
		if len(filtered) == 0 {
			filtered = []string{"__direct"}
		}
		g.Members = filtered
	}
}
