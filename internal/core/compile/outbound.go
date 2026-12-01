package compile

import (
	"encoding/json"
	"errors"
	"ferry/internal/core/policy"
	"ferry/internal/spec"
)

func compileOutbounds(s spec.RunSpec) ([]any, []any, error) {
	result := make([]any, 0, len(s.Nodes)+len(s.Groups)+2)
	endpoints := make([]any, 0)
	ids := make([]string, 0, len(s.Nodes))
	for _, node := range s.Nodes {
		data, err := policy.SanitizeOutbound(node.Outbound)
		if err != nil {
			return nil, nil, err
		}
		var outbound map[string]any
		if json.Unmarshal(data, &outbound) != nil {
			return nil, nil, errors.New("节点配置无效")
		}
		detour, err := node.EffectiveDetour()
		if err != nil {
			return nil, nil, err
		}
		if outbound["type"] == "wireguard" {
			endpoints = append(endpoints, compileWireGuardEndpoint(node.ID, outbound, detour))
		} else {
			outbound["tag"] = node.ID
			if detour != "" {
				outbound["detour"] = detour
			} else {
				delete(outbound, "detour")
			}
			result = append(result, outbound)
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
	result["type"] = "urltest"
	if group.TestURL != "" {
		result["url"] = group.TestURL
	}
	if group.Interval != "" {
		result["interval"] = group.Interval
	}
	tol := group.Tolerance
	if group.Type == "fallback" && tol == 0 {
		tol = 5000
	}
	if tol > 0 {
		result["tolerance"] = tol
	}
	if group.InterruptExist {
		result["interrupt_exist_connections"] = true
	}
	return result
}
