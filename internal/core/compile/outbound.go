package compile

import (
	"encoding/json"
	"errors"
	"ferry/internal/core/policy"
	"ferry/internal/spec"
	specpolicy "ferry/internal/spec/policy"
)

func compileOutbounds(s spec.RunSpec, bridges map[string]BridgeEndpoint) ([]any, []any, error) {
	result := make([]any, 0, len(s.Nodes)+len(s.Groups)+2)
	endpoints := make([]any, 0)
	ids := make([]string, 0, len(s.Nodes))
	for _, node := range s.Nodes {
		item, isEndpoint, err := compileNodeOutbound(node, bridges)
		if err != nil {
			return nil, nil, err
		}
		if isEndpoint {
			endpoints = append(endpoints, item)
		} else {
			result = append(result, item)
		}
		ids = append(ids, node.ID)
	}
	if len(s.Groups) == 0 {
		result = append(result, map[string]any{"type": "selector", "tag": ProxyTag, "outbounds": ids, "default": ids[0], "interrupt_exist_connections": true})
	}
	for _, group := range s.Groups {
		result = append(result, compileGroup(group))
	}
	result = append(result, map[string]any{"type": "direct", "tag": "__direct"})
	if usesBlockOutbound(s.Groups) {
		result = append(result, map[string]any{"type": "block", "tag": "__block"})
	}
	return result, endpoints, nil
}

func compileNodeOutbound(node spec.Node, bridges map[string]BridgeEndpoint) (any, bool, error) {
	data, err := policy.SanitizeOutbound(node.Outbound)
	if err != nil {
		return nil, false, err
	}
	var outbound map[string]any
	if json.Unmarshal(data, &outbound) != nil {
		return nil, false, errors.New("节点配置无效")
	}
	detour, err := node.EffectiveDetour()
	if err != nil {
		return nil, false, err
	}
	if specpolicy.OutboundNeedsXrayBridge(outbound) {
		if ep, ok := bridges[node.ID]; ok {
			bridged := map[string]any{
				"type": "socks", "tag": node.ID, "version": "5",
				"server": "127.0.0.1", "server_port": ep.Port,
				"username": ep.Username, "password": ep.Password,
			}
			if detour != "" {
				bridged["detour"] = detour
			}
			return bridged, false, nil
		}
		return map[string]any{"type": "block", "tag": node.ID}, false, nil
	}
	if outbound["type"] == "wireguard" {
		return compileWireGuardEndpoint(node.ID, outbound, detour), true, nil
	}
	outbound["tag"] = node.ID
	migrateLegacyDomainStrategy(outbound)
	if detour != "" {
		outbound["detour"] = detour
	} else {
		delete(outbound, "detour")
	}
	return outbound, false, nil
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
	if rawPeers, ok := o["peers"].([]any); ok && len(rawPeers) > 0 {
		for _, item := range rawPeers {
			if p, ok := item.(map[string]any); ok {
				cp := map[string]any{}
				for k, v := range p {
					cp[k] = v
				}
				if _, hasAllowed := cp["allowed_ips"]; !hasAllowed {
					cp["allowed_ips"] = []string{"0.0.0.0/0", "::/0"}
				}
				peers = append(peers, cp)
			}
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
