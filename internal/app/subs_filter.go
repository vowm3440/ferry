package app

import (
	"context"
	"errors"
	"regexp"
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
	next := s.session.declaredSnapshot()
	idx := savedSubIndex(next, id)
	if idx < 0 {
		return errors.New("订阅不存在")
	}
	sub := &next.Subs[idx]
	_, skipped, err := applySubFilter(sub.RawNodes, filter)
	if err != nil {
		return err
	}
	sub.Filter, sub.View.Filter, sub.View.Skipped = filter, filter, skipped
	syncDynamicGroups(&next)
	return s.session.reconfigureDeclared(ctx, next)
}
