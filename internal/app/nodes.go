package app

import (
	"context"
	"errors"
	"slices"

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
	BridgeMissing bool   `json:"bridgeMissing,omitempty"`
	LatencyMs     int    `json:"latencyMs"`
	LatencyStatus string `json:"latencyStatus"`
	LatencySource string `json:"latencySource,omitempty"`
	Selected      bool   `json:"selected"`
	Favorite      bool   `json:"favorite"`
}
type Group struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Type            string   `json:"type"`
	Members         []string `json:"members"`
	DeclaredMembers []string `json:"declaredMembers,omitempty"`
	ImplicitBlock   bool     `json:"implicitBlock,omitempty"`
	Selected        string   `json:"selected,omitempty"`
	TestURL         string   `json:"testUrl"`
	IntervalMin     int      `json:"intervalMin"`
	Tolerance       uint16   `json:"tolerance,omitempty"`
	InterruptExist  bool     `json:"interruptExist,omitempty"`
	StickyFallback  bool     `json:"stickyFallback,omitempty"`
	MatchRegex      string   `json:"matchRegex,omitempty"`
	ExcludeRegex    string   `json:"excludeRegex,omitempty"`
	SourceSubIDs    []string `json:"sourceSubIds,omitempty"`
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
	selected := desiredSelections(n.session.config, n.session.selected)
	for _, g := range n.session.config.Groups {
		view := n.groupView(g)
		view.Selected = selected[g.ID]
		if g.Type != "select" && len(g.Members) > 0 {
			view.Selected = g.Members[0]
		}
		view.ImplicitBlock = g.Type == "select" && view.Selected == "__block" && n.session.selected[g.ID] != "__block"
		list.Groups = append(list.Groups, view)
	}
	if len(list.Groups) == 0 && len(n.session.config.Nodes) > 0 {
		list.Groups = n.defaultGroup(selected["proxy"])
	}
	targetNames := n.detourLabelMap()
	bundledOMHY := n.session.omhyReadyFunc()
	for _, node := range n.session.config.Nodes {
		v, err := n.buildNodeView(node, list.Groups, targetNames, bundledOMHY)
		if err != nil {
			return NodeList{}, err
		}
		list.Nodes = append(list.Nodes, v)
	}
	return list, nil
}

func (n *Nodes) groupView(g spec.Group) Group {
	view := specGroupToView(g)
	view.DeclaredMembers = slices.Clone(n.session.declarations.Members[g.ID])
	return view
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

func (n *Nodes) buildNodeView(node spec.Node, groups []Group, targetNames map[string]string, bundledOMHY func() bool) (Node, error) {
	info, err := policy.OutboundDisplay(node.Outbound)
	if err != nil {
		return Node{}, errors.New("节点数据无效")
	}
	detour, err := node.ResolveDetour(info.Detour)
	if err != nil {
		return Node{}, err
	}
	v := Node{
		ID: node.ID, Tag: node.Tag, Alias: node.Alias, Name: node.DisplayName(), Type: info.Type,
		Server: info.Server, Port: info.Port, Detour: detour, DetourName: targetNames[detour],
		NeedsBridge: info.Bridge, BridgeMissing: info.Bridge != "" && !bridgeEnabledWith(n.session.config, info.Bridge, bundledOMHY),
		LatencyMs: -1, LatencyStatus: "idle", Favorite: n.session.favorites[node.ID],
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

func (n *Nodes) defaultGroup(selected string) []Group {
	members := make([]string, 0, len(n.session.config.Nodes))
	for _, node := range n.session.config.Nodes {
		members = append(members, node.ID)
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
	for _, h := range n.session.declarations.HiddenNodes {
		if h.id() == id {
			next := n.session.snapshot()
			if on {
				saveRef(&next.Declarations.Favorites, id, true)
			} else {
				delete(next.Declarations.Favorites, id)
			}
			return n.session.commit(next)
		}
	}
	return errors.New("节点不存在")
}
