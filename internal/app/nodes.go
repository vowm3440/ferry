package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"ferry/internal/spec"
	"ferry/internal/spec/policy"
)

type Node struct {
	ID            string `json:"id"`
	Tag           string `json:"tag"`
	Alias         string `json:"alias,omitempty"`
	Name          string `json:"name"`
	GroupID       string `json:"groupId"`
	Type          string `json:"type"`
	Server        string `json:"server"`
	Port          uint16 `json:"port"`
	Detour        string `json:"detour,omitempty"`
	DetourName    string `json:"detourName,omitempty"`
	NeedsBridge   string `json:"needsBridge,omitempty"`
	LatencyMs     int    `json:"latencyMs"`
	LatencyStatus string `json:"latencyStatus"`
	LatencySource string `json:"latencySource,omitempty"`
	Selected      bool   `json:"selected"`
	Favorite      bool   `json:"favorite"`
}
type Group struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Members        []string `json:"members"`
	Selected       string   `json:"selected,omitempty"`
	TestURL        string   `json:"testUrl"`
	IntervalMin    int      `json:"intervalMin"`
	Tolerance      uint16   `json:"tolerance,omitempty"`
	InterruptExist bool     `json:"interruptExist,omitempty"`
	StickyFallback bool     `json:"stickyFallback,omitempty"`
	MatchRegex     string   `json:"matchRegex,omitempty"`
	ExcludeRegex   string   `json:"excludeRegex,omitempty"`
	SourceSubIDs   []string `json:"sourceSubIds,omitempty"`
}
type NodeList struct {
	Groups []Group `json:"groups"`
	Nodes  []Node  `json:"nodes"`
}
type Nodes struct{ session *Session }

func (n *Nodes) List(context.Context) (NodeList, error) {
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	list := NodeList{Groups: []Group{}, Nodes: []Node{}}
	for _, g := range n.session.config.Groups {
		selected := n.session.selected[g.ID]
		if selected == "" && len(g.Members) > 0 {
			selected = g.Members[0]
		}
		interval, _ := time.ParseDuration(g.Interval) // already validated by RunSpec.
		list.Groups = append(list.Groups, Group{
			ID: g.ID, Name: g.Name, Type: g.Type, Members: slices.Clone(g.Members), Selected: selected,
			TestURL: g.TestURL, IntervalMin: int(interval.Minutes()), Tolerance: g.Tolerance,
			InterruptExist: g.InterruptExist, StickyFallback: g.StickyFallback,
			MatchRegex: g.MatchRegex, ExcludeRegex: g.ExcludeRegex,
			SourceSubIDs: slices.Clone(g.SourceSubIDs),
		})
	}
	if len(list.Groups) == 0 && len(n.session.config.Nodes) > 0 {
		list.Groups = n.defaultGroup()
	}
	targetNames := n.detourLabelMap()
	for _, node := range n.session.config.Nodes {
		v, err := n.buildNodeView(node, list.Groups, targetNames)
		if err != nil {
			return NodeList{}, err
		}
		list.Nodes = append(list.Nodes, v)
	}
	return list, nil
}

func (n *Nodes) detourLabelMap() map[string]string {
	labels := make(map[string]string, len(n.session.config.Nodes)+len(n.session.config.Groups))
	for _, node := range n.session.config.Nodes {
		labels[node.ID] = node.DisplayName()
	}
	for _, g := range n.session.config.Groups {
		labels[g.ID] = g.Name
	}
	return labels
}

func (n *Nodes) buildNodeView(node spec.Node, groups []Group, targetNames map[string]string) (Node, error) {
	var display struct {
		Type   string `json:"type"`
		Server string `json:"server"`
		Port   uint16 `json:"server_port"`
	}
	if json.Unmarshal(node.Outbound, &display) != nil {
		return Node{}, errors.New("节点数据无效")
	}
	detour, _ := node.EffectiveDetour()
	bridge := ""
	if policy.NeedsXrayBridge(node.Outbound) {
		bridge = "xray"
	}
	v := Node{
		ID: node.ID, Tag: node.Tag, Alias: node.Alias, Name: node.DisplayName(), Type: display.Type,
		Server: display.Server, Port: display.Port, Detour: detour, DetourName: targetNames[detour],
		NeedsBridge: bridge, LatencyMs: -1, LatencyStatus: "idle", Favorite: n.session.favorites[node.ID],
	}
	n.session.inspection.mu.Lock()
	if measured, ok := n.session.inspection.latencies[node.ID]; ok {
		v.LatencyMs, v.LatencyStatus, v.LatencySource = measured.Milliseconds, measured.Status, measured.Source
	}
	n.session.inspection.mu.Unlock()
	for _, group := range groups {
		if slices.Contains(group.Members, node.ID) {
			v.GroupID = group.ID
			v.Selected = group.Selected == node.ID
			break
		}
	}
	return v, nil
}

func (n *Nodes) defaultGroup() []Group {
	members := make([]string, 0, len(n.session.config.Nodes))
	for _, node := range n.session.config.Nodes {
		members = append(members, node.ID)
	}
	selected := n.session.selected["proxy"]
	if selected == "" {
		selected = members[0]
	}
	return []Group{{ID: "proxy", Name: "代理", Type: "select", Members: members, Selected: selected}}
}

func (n *Nodes) SetFavorite(_ context.Context, id string, on bool) error {
	n.session.mu.Lock()
	defer n.session.mu.Unlock()
	for _, node := range n.session.config.Nodes {
		if node.ID == id {
			next := n.session.snapshot()
			next.Favorites[id] = on
			return n.session.commit(next)
		}
	}
	return errors.New("节点不存在")
}
