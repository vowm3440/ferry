package convert

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"ferry/internal/safefetch"
	"ferry/internal/spec"
	"fmt"
	"slices"
	"strconv"
	"time"
)

const fallbackDefaultTolerance uint16 = 5000

var (
	clashGroupFields = []string{
		"name", "type", "proxies", "url", "interval", "tolerance",
		"icon", "hidden", "lazy", "disable-udp", "timeout", "max-failed-times",
		"expected-status", "strategy", "include-all", "include-all-proxies",
		"include-all-providers", "filter", "exclude-filter", "exclude-type", "use",
	}
	singboxGroupFields = []string{
		"tag", "type", "outbounds", "url", "interval", "default", "tolerance",
		"interrupt_exist_connections", "idle_timeout",
	}
)

type groupDraft struct {
	name, kind, url, interval string
	tolerance                 uint16
	members                   []string
}

type groupResolver struct {
	drafts   map[string]groupDraft
	names    map[string]string
	resolved map[string]spec.Group
	visiting map[string]bool
	failed   map[string]bool
	skipped  []Skipped
}

func (r *Result) normalizeImportedProbes() {
	replaced := false
	for i := range r.Groups {
		if safefetch.NormalizeImportedProbe(&r.Groups[i].TestURL) {
			replaced = true
		}
	}
	if replaced {
		r.Warnings = append(r.Warnings, safefetch.ProbeReplacementWarning)
	}
}

func convertGroups(items []any, format string, names map[string]string) ([]spec.Group, []Skipped, error) {
	if len(items) > spec.MaxGroups {
		return nil, nil, errors.New("订阅分组超过限制")
	}
	r := groupResolver{
		drafts: map[string]groupDraft{}, names: names,
		resolved: map[string]spec.Group{}, visiting: map[string]bool{}, failed: map[string]bool{},
	}
	order := []string{}
	for _, item := range items {
		raw, ok := item.(map[string]any)
		if !ok {
			return nil, nil, errors.New("分组格式无效")
		}
		g, reason := readGroup(raw, format)
		if reason != "" {
			r.skipped = append(r.skipped, Skipped{Reason: reason})
			continue
		}
		if _, exists := r.drafts[g.name]; exists || names[g.name] != "" {
			r.skipped = append(r.skipped, Skipped{Reason: "分组名称重复或与节点名称冲突，已跳过"})
			continue
		}
		r.drafts[g.name] = g
		order = append(order, g.name)
	}
	result := []spec.Group{}
	for _, name := range order {
		if id := r.resolve(name, 0); id != "" {
			result = append(result, r.resolved[name])
		}
	}
	return result, r.skipped, nil
}

func (r *groupResolver) resolve(name string, depth int) string {
	if id := r.names[name]; id != "" {
		return id
	}
	if g, ok := r.resolved[name]; ok {
		return g.ID
	}
	if r.failed[name] {
		return ""
	}
	draft, ok := r.drafts[name]
	if !ok || depth > 16 || r.visiting[name] {
		return ""
	}
	r.visiting[name] = true
	defer func() { r.visiting[name] = false }()
	g := spec.Group{
		Name: draft.name, Type: draft.kind, TestURL: draft.url,
		Interval: draft.interval, Tolerance: draft.tolerance, Members: []string{},
	}
	for _, member := range draft.members {
		id := r.resolve(member, depth+1)
		if id != "" && !slices.Contains(g.Members, id) {
			g.Members = append(g.Members, id)
		}
	}
	if len(g.Members) == 0 {
		r.failed[name] = true
		r.skipped = append(r.skipped, Skipped{Reason: "分组无可用成员，已跳过"})
		return ""
	}
	data, err := json.Marshal(g)
	if err != nil {
		r.failed[name] = true
		return ""
	}
	sum := sha256.Sum256(data)
	g.ID = "g-" + hex.EncodeToString(sum[:8])
	r.resolved[name] = g
	return g.ID
}

func readGroup(raw map[string]any, format string) (groupDraft, string) {
	nameKey, membersKey, known := "name", "proxies", clashGroupFields
	if format == "singbox" {
		nameKey, membersKey, known = "tag", "outbounds", singboxGroupFields
	}
	for key := range raw {
		if !containsKey(known, key) {
			return groupDraft{}, "订阅分组含暂不支持的字段，已跳过"
		}
	}
	var g groupDraft
	g.name, _ = raw[nameKey].(string)
	rawKind, _ := raw["type"].(string)
	kind, isFallback, reason := normalizeGroupKind(rawKind)
	if g.name == "" || reason != "" {
		if reason == "" {
			reason = "分组名称无效，已跳过"
		}
		return groupDraft{}, reason
	}
	g.kind = kind
	if reason := readGroupProbeFields(raw, format, isFallback, &g); reason != "" {
		return groupDraft{}, reason
	}
	members, err := groupMembers(raw[membersKey], raw["default"])
	if err != nil {
		return groupDraft{}, err.Error() + "，已跳过"
	}
	g.members = members
	return g, ""
}

func normalizeGroupKind(rawKind string) (string, bool, string) {
	switch rawKind {
	case "select", "selector":
		return "select", false, ""
	case "urltest", "url-test":
		return "urltest", false, ""
	case "fallback":
		return "fallback", true, ""
	default:
		if plainWord(rawKind) {
			return "", false, "暂不支持 " + rawKind + " 类型分组，已跳过"
		}
		return "", false, "分组类型无效，已跳过"
	}
}

func readGroupProbeFields(raw map[string]any, format string, isFallback bool, g *groupDraft) string {
	if value, exists := raw["url"]; exists && value != nil {
		text, ok := value.(string)
		if !ok {
			text = "invalid"
		}
		g.url = text
	}
	if value, exists := raw["interval"]; exists && value != nil {
		interval, err := groupInterval(value, format)
		if err != nil {
			return err.Error() + "，已跳过"
		}
		g.interval = interval
	}
	if value, exists := raw["tolerance"]; exists && value != nil {
		tol, err := groupTolerance(value)
		if err != nil {
			return err.Error() + "，已跳过"
		}
		g.tolerance = tol
	}
	if isFallback && g.tolerance == 0 {
		g.tolerance = fallbackDefaultTolerance
	}
	return ""
}

func groupTolerance(value any) (uint16, error) {
	ms, err := strconv.Atoi(fmt.Sprint(value))
	if err != nil || ms < 0 || ms > 60000 {
		return 0, errors.New("分组测速容差无效")
	}
	return uint16(ms), nil
}

func groupMembers(value, preferred any) ([]string, error) {
	raw, ok := value.([]any)
	if !ok || len(raw) == 0 || len(raw) > spec.MaxNodes {
		return nil, errors.New("分组成员无效")
	}
	members := []string{}
	for _, item := range raw {
		name, ok := item.(string)
		if !ok || name == "" {
			return nil, errors.New("分组成员无效")
		}
		members = append(members, name)
	}
	if preferred != nil {
		selected, ok := preferred.(string)
		if !ok {
			return nil, errors.New("默认分组成员无效")
		}
		if selected != "" {
			index := slices.Index(members, selected)
			if index >= 0 {
				members = append([]string{selected}, slices.Delete(slices.Clone(members), index, index+1)...)
			}
		}
	}
	return members, nil
}

func groupInterval(value any, format string) (string, error) {
	if format == "singbox" {
		text, ok := value.(string)
		if !ok {
			return "", errors.New("分组测速间隔无效")
		}
		if duration, err := time.ParseDuration(text); err == nil && duration > 0 && duration < time.Minute {
			return "1m", nil
		}
		return text, nil
	}
	seconds, err := strconv.Atoi(fmt.Sprint(value))
	if err != nil || seconds < 0 || seconds > 86400 {
		return "", errors.New("分组测速间隔无效")
	}
	if seconds == 0 {
		return "", nil
	}
	if seconds < 60 {
		return "1m", nil
	}
	return (time.Duration(seconds) * time.Second).String(), nil
}
