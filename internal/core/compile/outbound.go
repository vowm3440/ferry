package compile

import (
	"ferry/internal/spec"
	"maps"
)

func compileOutbounds(nodes []spec.ParsedNode, groups []spec.Group, bridges map[string]BridgeEndpoint) ([]any, []any) {
	result := make([]any, 0, len(nodes)+len(groups)+2)
	endpoints := make([]any, 0)
	ids := make([]string, 0, len(nodes))
	for _, node := range nodes {
		item, isEndpoint := compileNodeOutbound(node, bridges)
		if isEndpoint {
			endpoints = append(endpoints, item)
		} else {
			result = append(result, item)
		}
		ids = append(ids, node.ID)
	}
	if len(groups) == 0 {
		result = append(result, map[string]any{"type": "selector", "tag": ProxyTag, "outbounds": ids, "default": ids[0], "interrupt_exist_connections": true})
	}
	for _, group := range groups {
		result = append(result, compileGroup(group))
	}
	result = append(result, map[string]any{"type": "direct", "tag": "__direct"})
	if usesBlockOutbound(groups) {
		result = append(result, map[string]any{"type": "block", "tag": "__block"})
	}
	return result, endpoints
}

func compileNodeOutbound(node spec.ParsedNode, bridges map[string]BridgeEndpoint) (map[string]any, bool) {
	if node.Bridge != "" {
		if ep, ok := bridges[node.ID]; ok {
			return map[string]any{
				"type": "socks", "tag": node.ID, "version": "5",
				"server": "127.0.0.1", "server_port": ep.Port,
				"username": ep.Username, "password": ep.Password,
			}, false
		}
		return map[string]any{"type": "block", "tag": node.ID}, false
	}
	if node.Kind == "wireguard" {
		return compileWireGuardEndpoint(node.ID, node.Fields, node.Detour), true
	}
	outbound := maps.Clone(node.Fields)
	outbound["tag"] = node.ID
	migrateLegacyDomainStrategy(outbound)
	if node.Detour != "" {
		outbound["detour"] = node.Detour
	}
	return outbound, false
}

func migrateLegacyDomainStrategy(o map[string]any) {
	raw, exists := o["domain_strategy"]
	if !exists {
		return
	}
	delete(o, "domain_strategy")
	strategy, _ := raw.(string)
	if strategy != "" {
		o["domain_resolver"] = map[string]any{
			"server":   "__dns_direct",
			"strategy": strategy,
		}
	}
}

func usesBlockOutbound(groups []spec.Group) bool {
	for _, g := range groups {
		for _, m := range g.Members {
			if m == "__block" {
				return true
			}
		}
	}
	return false
}

func compileWireGuardEndpoint(tag string, o map[string]any, detour string) map[string]any {
	peers := []any{}
	if rawPeers, ok := o["peers"].([]any); ok {
		for _, item := range rawPeers {
			peer := item.(map[string]any)
			if _, hasAllowed := peer["allowed_ips"]; !hasAllowed {
				peer = maps.Clone(peer)
				peer["allowed_ips"] = []string{"0.0.0.0/0", "::/0"}
			}
			peers = append(peers, peer)
		}
	} else {
		peer := map[string]any{
			"address":     o["server"],
			"port":        o["server_port"],
			"public_key":  o["peer_public_key"],
			"allowed_ips": []string{"0.0.0.0/0", "::/0"},
		}
		for _, k := range []string{"pre_shared_key", "reserved", "persistent_keepalive_interval"} {
			if v, ok := o[k]; ok {
				peer[k] = v
			}
		}
		peers = append(peers, peer)
	}
	ep := map[string]any{
		"type":        "wireguard",
		"tag":         tag,
		"address":     o["local_address"],
		"private_key": o["private_key"],
		"peers":       peers,
	}
	for _, k := range []string{"mtu", "workers"} {
		if v, ok := o[k]; ok {
			ep[k] = v
		}
	}
	if detour != "" {
		ep["detour"] = detour
	}
	return ep
}

func compileGroup(group spec.Group) map[string]any {
	result := map[string]any{"type": "selector", "tag": group.ID, "outbounds": group.Members}
	if group.Type == "select" {
		result["default"] = group.Members[0]
		result["interrupt_exist_connections"] = true
		return result
	}
	if group.Type == "fallback" {
		result["default"] = group.Members[0]
		if group.InterruptExist {
			result["interrupt_exist_connections"] = true
		}
		return result
	}
	result["type"] = "urltest"
	if group.TestURL != "" {
		result["url"] = group.TestURL
	}
	if group.Interval != "" {
		result["interval"] = group.Interval
	}
	if group.Tolerance > 0 {
		result["tolerance"] = group.Tolerance
	}
	if group.InterruptExist {
		result["interrupt_exist_connections"] = true
	}
	return result
}
