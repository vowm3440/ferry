package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"ferry/internal/convert"
	"ferry/internal/spec"
)

const (
	defaultSubName  = "手动导入"
	maxSubNameRunes = 64
)

// Subscription follows docs/plan/api.md. Skipped is only filled in the value
// returned by an import; it explains lines that were not imported.
type Subscription struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	URLMasked      string            `json:"urlMasked"`
	NodeCount      int               `json:"nodeCount"`
	GroupCount     int               `json:"groupCount"`
	UsedBytes      int64             `json:"usedBytes"`
	TotalBytes     int64             `json:"totalBytes"`
	RemainingBytes int64             `json:"remainingBytes,omitempty"`
	ExpiresAt      int64             `json:"expiresAt"`
	LastUpdatedAt  int64             `json:"lastUpdatedAt"`
	IntervalHours  int               `json:"intervalHours"`
	AutoUpdate     bool              `json:"autoUpdate"`
	UserAgent      string            `json:"userAgent"`
	Status         string            `json:"status"`
	Error          string            `json:"error,omitempty"`
	Skipped        []convert.Skipped `json:"skipped,omitempty"`
	Warnings       []string          `json:"warnings,omitempty"`
	Filter         SubFilter         `json:"filter,omitempty"`
	WebPageURL     string            `json:"webPageUrl,omitempty"`
	SupportURL     string            `json:"supportUrl,omitempty"`
	Announce       string            `json:"announce,omitempty"`
}

// subscription is the session record: the public value plus the nodes it owns.
type subscription struct {
	shadowedNodeIDs []string
	sourceRefs      []string
	rawGroups       []spec.Group
	view            Subscription
	nodeIDs         []string
	rawNodes        []spec.Node
	groupIDs        []string
	url             string
	customUA        string
	filter          SubFilter
}

func cloneSpecNodes(nodes []spec.Node) []spec.Node { return spec.CloneNodes(nodes) }

type Subs struct{ session *Session }

// Subs returns the subscription service of this session.
func (s *Session) Subs() *Subs { return &Subs{s} }

func (s *Subs) List(context.Context) ([]Subscription, error) {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	list := make([]Subscription, 0, len(s.session.subs))
	bundledOMHY := s.session.omhyReadyFunc()
	for i := range s.session.subs {
		sub := &s.session.subs[i]
		backfillSubUsage(sub, s.session.config.Nodes)
		list = append(list, sub.view.clone().withBridgeWarnings(s.session.config, sub.rawNodes, bundledOMHY))
	}
	return list, nil
}

// AddFromText imports pasted share links. Nodes live for this session only.
func (s *Subs) AddFromText(ctx context.Context, name, text string) (Subscription, error) {
	name, err := subName(name)
	if err != nil {
		return Subscription{}, err
	}
	parsed, err := convert.ParseText(text)
	if err != nil {
		return Subscription{}, err
	}
	var view Subscription
	applyDetectedUsage(&view, text, parsed.Nodes)
	return s.add(ctx, name, parsed, "", "", view)
}

func (s *Subs) add(ctx context.Context, name string, parsed convert.Result, source, customUA string, view Subscription) (Subscription, error) {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	next := s.session.declaredSnapshot()
	if len(next.Subs) == 0 {
		prepareFirstSubscription(&next)
	}
	fresh, groups, skipped := uniqueSourceObjects(parsed, reservedSourceIDs(next, ""))
	if len(fresh) == 0 {
		return Subscription{}, noNodesError(skipped)
	}
	next.Config.Nodes = append(next.Config.Nodes, spec.CloneNodes(fresh)...)
	groupIDs := mergeImportedGroups(&next.Config, spec.CloneGroups(groups))
	id, err := newSubID()
	if err != nil {
		return Subscription{}, err
	}
	view.ID, view.Name, view.NodeCount = id, name, len(fresh)
	view.GroupCount = len(groupIDs)
	view.Warnings = mergeSubWarnings(view.Warnings, parsed.Warnings)
	view.LastUpdatedAt, view.Status = time.Now().UnixMilli(), "ok"
	next.Subs = append(next.Subs, savedSubscription{
		View: view, NodeIDs: nodeIDs(fresh), RawNodes: cloneSpecNodes(fresh), SourceRefs: sourceReferences(fresh, groups),
		GroupIDs: groupIDs, RawGroups: spec.CloneGroups(groups), URL: source, CustomUA: customUA, Filter: view.Filter,
	})
	if !validSourceFragment(next.Subs[len(next.Subs)-1]) {
		return Subscription{}, errReferences
	}
	deleted := map[string]bool{}
	includeDeletedSources(next, deleted)
	purgeReferences(&next, deleted)
	syncDynamicGroups(&next)
	if err := s.session.reconfigureDeclared(ctx, next); err != nil {
		return Subscription{}, err
	}
	view.Skipped = skipped
	return view.withBridgeWarnings(s.session.config, fresh, s.session.omhyReadyFunc()), nil
}

func filterValidSelections(cfg spec.RunSpec, sel map[string]string) map[string]string {
	out := map[string]string{}
	if !slices.ContainsFunc(cfg.Groups, func(g spec.Group) bool { return g.ID == "proxy" }) {
		// The built-in selector preference is retained when custom groups
		// temporarily take its place. Only actual groups reach the core.
		if target := sel["proxy"]; target != "" {
			if slices.ContainsFunc(cfg.Nodes, func(n spec.Node) bool { return n.ID == target }) {
				out["proxy"] = target
			}
		}
	}
	for _, g := range cfg.Groups {
		if g.Type == "select" {
			if target := sel[g.ID]; target != "" && slices.Contains(g.Members, target) {
				out[g.ID] = target
			}
		}
	}
	return out
}

func mergeSubWarnings(existing, extra []string) []string {
	if len(extra) == 0 {
		return existing
	}
	out := slices.Clone(existing)
	for _, w := range extra {
		if w != "" && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

func validateImportedConfig(config spec.RunSpec) error {
	if err := config.Validate(); err != nil {
		return errors.New("导入的节点未通过校验")
	}
	data, err := json.Marshal(config)
	if err != nil {
		return errors.New("无法生成内核配置")
	}
	if len(data) > spec.MaxBytes {
		return errors.New("导入后的总配置超过 4 MiB 限制，请减少节点数量")
	}
	return nil
}

// Remove deletes a subscription together with the nodes it brought in.
func (s *Subs) Remove(ctx context.Context, id string) error {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	index := slices.IndexFunc(s.session.subs, func(sub subscription) bool { return sub.view.ID == id })
	if index < 0 {
		return errors.New("订阅不存在")
	}
	next := s.session.declaredSnapshot()
	sub := next.Subs[index]
	removed := map[string]bool{}
	for _, n := range sub.ownedSourceNodes() {
		removed[n.ID] = true
	}
	for _, id := range sub.NodeIDs {
		removed[id] = true
	}
	for _, g := range sub.RawGroups {
		removed[g.ID] = true
	}
	for _, id := range sub.GroupIDs {
		removed[id] = true
	}
	next.Config.Nodes = slices.DeleteFunc(next.Config.Nodes, func(n spec.Node) bool { return removed[n.ID] })
	next.Config.Groups = slices.DeleteFunc(next.Config.Groups, func(g spec.Group) bool { return removed[g.ID] })
	next.Subs = slices.Delete(next.Subs, index, index+1)
	purgeReferences(&next, removed)
	removeDynamicSource(&next, id)
	syncDynamicGroups(&next)
	return s.session.reconfigureDeclared(ctx, next)
}

func subName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return defaultSubName, nil
	}
	if utf8.RuneCountInString(name) > maxSubNameRunes || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", errors.New("名称无效：最多 64 个字符，且不能包含控制字符")
	}
	return name, nil
}

// IDs remain reserved by the upstream owner even when its active projection
// omits an object. A second subscription cannot acquire one by racing a filter.
func reservedSourceIDs(state savedSession, replacing string) map[string]bool {
	known := map[string]bool{}
	for _, n := range state.Config.Nodes {
		known[n.ID] = true
	}
	for _, g := range state.Config.Groups {
		known[g.ID] = true
	}
	for _, sub := range state.Subs {
		for _, n := range sub.ownedSourceNodes() {
			known[n.ID] = true
		}
		for _, g := range sub.RawGroups {
			known[g.ID] = true
		}
	}
	if i := savedSubIndex(state, replacing); i >= 0 {
		for _, n := range state.Subs[i].ownedSourceNodes() {
			delete(known, n.ID)
		}
		for _, g := range state.Subs[i].RawGroups {
			delete(known, g.ID)
		}
	}
	return known
}

func uniqueSourceObjects(parsed convert.Result, known map[string]bool) ([]spec.Node, []spec.Group, []convert.Skipped) {
	var fresh []spec.Node
	var groups []spec.Group
	skipped := slices.Clone(parsed.Skipped)
	for _, n := range parsed.Nodes {
		if known[n.ID] {
			skipped = append(skipped, convert.Skipped{Reason: "节点已存在：" + n.Tag})
			continue
		}
		known[n.ID] = true
		fresh = append(fresh, n)
	}
	for _, g := range parsed.Groups {
		if !known[g.ID] {
			groups = append(groups, g)
			known[g.ID] = true
		}
	}
	return fresh, groups, skipped
}

func noNodesError(skipped []convert.Skipped) error {
	if len(skipped) == 0 {
		return errors.New("没有可导入的节点")
	}
	first := skipped[0]
	message := "没有可导入的节点：" + first.Reason
	if first.Line > 0 {
		message = "没有可导入的节点：第 " + strconv.Itoa(first.Line) + " 行" + first.Reason
	}
	if len(skipped) > 1 {
		message += "（共 " + strconv.Itoa(len(skipped)) + " 行被跳过）"
	}
	return errors.New(message)
}

func nodeIDs(nodes []spec.Node) []string {
	ids := make([]string, 0, len(nodes))
	for _, node := range nodes {
		ids = append(ids, node.ID)
	}
	return ids
}

func newSubID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", errors.New("无法生成订阅标识")
	}
	return "s-" + hex.EncodeToString(raw[:]), nil
}
