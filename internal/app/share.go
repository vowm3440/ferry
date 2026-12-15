package app

import (
	"context"
	"errors"
	"ferry/internal/convert"
	"ferry/internal/spec"
	"io"
	"os"
	"path/filepath"
	"slices"
)

func (s *Subs) Export(_ context.Context, id, format string) (string, error) {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	index := slices.IndexFunc(s.session.subs, func(sub subscription) bool { return sub.view.ID == id })
	if index < 0 {
		return "", errors.New("订阅不存在")
	}
	sub := s.session.subs[index]
	nodes := []spec.Node{}
	groups := []spec.Group{}
	for _, node := range s.session.config.Nodes {
		if slices.Contains(sub.nodeIDs, node.ID) {
			nodes = append(nodes, node)
		}
	}
	for _, group := range s.session.config.Groups {
		if slices.Contains(sub.groupIDs, group.ID) {
			groups = append(groups, group)
		}
	}
	return convert.Export(nodes, groups, format)
}

func (s *Subs) ExportNode(_ context.Context, id, format string) (string, error) {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	idx := slices.IndexFunc(s.session.config.Nodes, func(n spec.Node) bool { return n.ID == id })
	if idx < 0 {
		return "", errors.New("节点不存在")
	}
	node := s.session.config.Nodes[idx]
	if format == "uri" || format == "base64" {
		switch node.OutboundType() {
		case "oh-my-hysteria":
			// The exporter must see the complete node to reject lossy links.
			return convert.Export([]spec.Node{node}, nil, format)
		case "hysteria2":
			if detour, err := node.EffectiveDetour(); err != nil || detour != "" {
				return "", errors.New("Hysteria2 前置代理无法完整表示为 URI，请使用 Clash 或 sing-box JSON")
			}
		}
		node.Detour = ""
		if clean, err := stripOutboundDetour(node.Outbound); err == nil {
			node.Outbound = clean
		}
		return convert.Export([]spec.Node{node}, nil, format)
	}
	nodes, groups := collectNodeExportDeps(s.session.config, node)
	return convert.Export(nodes, groups, format)
}

func collectNodeExportDeps(cfg spec.RunSpec, root spec.Node) ([]spec.Node, []spec.Group) {
	seenNodes := map[string]bool{root.ID: true}
	seenGroups := map[string]bool{}
	nodes := []spec.Node{root}
	groups := []spec.Group{}
	queue := []string{}
	if d, _ := root.EffectiveDetour(); d != "" {
		queue = append(queue, d)
	}
	for len(queue) > 0 {
		target := queue[0]
		queue = queue[1:]
		if idx := slices.IndexFunc(cfg.Nodes, func(n spec.Node) bool { return n.ID == target }); idx >= 0 && !seenNodes[target] {
			seenNodes[target] = true
			nodes = append(nodes, cfg.Nodes[idx])
			if d, _ := cfg.Nodes[idx].EffectiveDetour(); d != "" {
				queue = append(queue, d)
			}
		} else if idx := slices.IndexFunc(cfg.Groups, func(g spec.Group) bool { return g.ID == target }); idx >= 0 && !seenGroups[target] {
			seenGroups[target] = true
			groups = append(groups, cfg.Groups[idx])
			queue = append(queue, cfg.Groups[idx].Members...)
		}
	}
	return nodes, groups
}

func (s *Subs) AddFromFile(ctx context.Context, path string) (Subscription, error) {
	file, err := os.Open(path)
	if err != nil {
		return Subscription{}, errors.New("无法读取节点文件")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, convert.MaxBytes+1))
	if err != nil || len(data) > convert.MaxBytes {
		return Subscription{}, errors.New("节点文件读取失败或超过 10 MiB")
	}
	return s.AddFromText(ctx, filepath.Base(path), string(data))
}
