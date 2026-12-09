package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ferry/internal/spec"
)

func (n *Nodes) SaveGroup(ctx context.Context, group Group) (Group, error) {
	specGrp, err := toSpecGroup(group)
	if err != nil {
		return Group{}, err
	}
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.declaredSnapshot()
	next.Config.Groups = upsertSpecGroup(next.Config.Groups, specGrp)
	next.DeveloperAssets.claimGroup(specGrp.ID)
	if len(next.Config.Groups) > spec.MaxGroups {
		return Group{}, errors.New("分组数量超过限制")
	}
	syncDynamicGroups(&next)
	if err := n.session.reconfigureDeclared(ctx, next); err != nil {
		return Group{}, err
	}
	return n.groupView(findSpecGroup(n.session.config.Groups, specGrp.ID)), nil
}

func findSpecGroup(groups []spec.Group, id string) spec.Group {
	for _, g := range groups {
		if g.ID == id {
			return g
		}
	}
	return spec.Group{}
}

func specGroupToView(g spec.Group) Group {
	interval, _ := time.ParseDuration(g.Interval)
	return Group{
		ID: g.ID, Name: g.Name, Type: g.Type, Members: slices.Clone(g.Members),
		TestURL: g.TestURL, IntervalMin: int(interval.Minutes()), Tolerance: g.Tolerance,
		InterruptExist: g.InterruptExist, StickyFallback: g.StickyFallback,
		MatchRegex: g.MatchRegex, ExcludeRegex: g.ExcludeRegex,
		SourceSubIDs: slices.Clone(g.SourceSubIDs),
	}
}

func (n *Nodes) RemoveGroup(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	next := n.session.declaredSnapshot()
	idx := slices.IndexFunc(next.Config.Groups, func(g spec.Group) bool { return g.ID == id })
	if idx < 0 {
		if id == "proxy" {
			return errors.New("默认代理分组不可删除")
		}
		return errors.New("分组不存在")
	}
	next.DeveloperAssets.claimGroup(id)
	next.Config.Groups = slices.Delete(slices.Clone(next.Config.Groups), idx, idx+1)
	for i := range next.Subs {
		next.Subs[i].GroupIDs = slices.DeleteFunc(slices.Clone(next.Subs[i].GroupIDs), func(gid string) bool { return gid == id })
		next.Subs[i].View.GroupCount = len(next.Subs[i].GroupIDs)
	}
	active := n.session.config
	active.Groups = slices.DeleteFunc(slices.Clone(active.Groups), func(g spec.Group) bool { return g.ID == id })
	if err := active.Validate(); err != nil {
		return errors.New("其它分组、前置代理、额外入站或规则仍引用此分组，请先移除对应引用")
	}
	purgeReferences(&next, map[string]bool{id: true})
	return n.session.reconfigureDeclared(ctx, next)
}

func toSpecGroup(group Group) (spec.Group, error) {
	name := strings.TrimSpace(group.Name)
	if name == "" || len(name) > 256 || strings.ContainsFunc(name, unicode.IsControl) {
		return spec.Group{}, errors.New("分组名称无效")
	}
	if group.Type != "select" && group.Type != "urltest" && group.Type != "fallback" {
		return spec.Group{}, errors.New("分组类型仅支持手动选择、自动测速或故障转移")
	}
	matchRe := strings.TrimSpace(group.MatchRegex)
	excRe := strings.TrimSpace(group.ExcludeRegex)
	dynamic := matchRe != "" || excRe != "" || len(group.SourceSubIDs) > 0
	if !dynamic && len(group.Members) == 0 {
		return spec.Group{}, errors.New("请至少选择一个节点或子分组")
	}
	id, err := resolveGroupID(group.ID)
	if err != nil {
		return spec.Group{}, err
	}
	testURL, interval, tol, err := groupProbeSettings(group)
	if err != nil {
		return spec.Group{}, err
	}
	members := slices.Clone(group.Members)
	if len(members) == 0 {
		members = []string{"__block"}
	}
	return spec.Group{
		ID: id, Name: name, Type: group.Type, Members: members, TestURL: testURL,
		Interval: interval, Tolerance: tol, InterruptExist: group.InterruptExist,
		StickyFallback: group.Type == "fallback" && group.StickyFallback,
		MatchRegex:     matchRe, ExcludeRegex: excRe, SourceSubIDs: slices.Clone(group.SourceSubIDs),
	}, nil
}

func resolveGroupID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id != "" {
		return id, nil
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", errors.New("无法生成分组标识")
	}
	return "g-" + hex.EncodeToString(buf[:]), nil
}

func groupProbeSettings(group Group) (string, string, uint16, error) {
	if group.Type != "urltest" && group.Type != "fallback" {
		return "", "", 0, nil
	}
	mins := group.IntervalMin
	if mins <= 0 {
		mins = 5
	}
	if mins < 1 || mins > 1440 {
		return "", "", 0, errors.New("测速间隔必须在 1 分钟到 24 小时之间")
	}
	tol := group.Tolerance
	if group.Type == "fallback" && tol == 0 {
		tol = 5000
	}
	return strings.TrimSpace(group.TestURL), strconv.Itoa(mins) + "m", tol, nil
}

func upsertSpecGroup(groups []spec.Group, target spec.Group) []spec.Group {
	out := slices.Clone(groups)
	for i, existing := range out {
		if existing.ID == target.ID {
			out[i] = target
			return out
		}
	}
	return append(out, target)
}
