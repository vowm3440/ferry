package convert

import (
	"encoding/base64"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

func parseWireGuard(line string) (draft, string) {
	u, q, reason := parseURL(line, "")
	if reason != "" {
		return draft{}, reason
	}
	if _, present := u.User.Password(); present {
		return draft{}, "WireGuard 私钥格式无效"
	}
	privKey := u.User.Username()
	if privKey == "" {
		return draft{}, "WireGuard 缺少私钥"
	}
	o := base("wireguard", u)
	o["private_key"] = privKey
	o["peer_public_key"] = q.Get("publickey")
	addrs, ok := parseWGAddressList(q.Get("address"))
	if !ok {
		return draft{}, "WireGuard 本地地址无效"
	}
	o["local_address"] = addrs
	if psk := q.Get("presharedkey"); psk != "" {
		o["pre_shared_key"] = psk
	}
	if reason := applyWGExtras(o, q); reason != "" {
		return draft{}, reason
	}
	known := []string{"publickey", "address", "presharedkey", "reserved", "mtu", "keepalive"}
	return draft{name: u.Fragment, outbound: o}, unsupportedParam(q, known...)
}

func applyWGExtras(o map[string]any, q url.Values) string {
	if raw := q.Get("mtu"); raw != "" {
		mtu, err := strconv.Atoi(raw)
		if err != nil {
			return "WireGuard MTU 无效"
		}
		o["mtu"] = mtu
	}
	if raw := q.Get("keepalive"); raw != "" {
		ka, err := strconv.Atoi(raw)
		if err != nil || ka < 0 || ka > 65535 {
			return "WireGuard keepalive 参数无效"
		}
		o["persistent_keepalive_interval"] = ka
	}
	if raw := q.Get("reserved"); raw != "" {
		res, ok := decodeWGReserved(raw)
		if !ok {
			return "WireGuard reserved 必须为 3 个字节或有效 Base64"
		}
		o["reserved"] = res
	}
	return ""
}

func decodeWGReserved(raw any) ([]int, bool) {
	switch v := raw.(type) {
	case string:
		return decodeWGReservedString(strings.TrimSpace(v))
	case []any:
		return decodeWGReservedSlice(v)
	default:
		return nil, false
	}
}

func decodeWGReservedString(s string) ([]int, bool) {
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ",")
		if len(parts) != 3 {
			return nil, false
		}
		res := make([]int, 3)
		for i, part := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(part))
			if err != nil || n < 0 || n > 255 {
				return nil, false
			}
			res[i] = n
		}
		return res, true
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(s); err == nil && len(decoded) == 3 {
			return []int{int(decoded[0]), int(decoded[1]), int(decoded[2])}, true
		}
	}
	return nil, false
}

func decodeWGReservedSlice(v []any) ([]int, bool) {
	if len(v) != 3 {
		return nil, false
	}
	res := make([]int, 3)
	for i, item := range v {
		switch n := item.(type) {
		case int:
			if n < 0 || n > 255 {
				return nil, false
			}
			res[i] = n
		case float64:
			if float64(int(n)) != n || n < 0 || n > 255 {
				return nil, false
			}
			res[i] = int(n)
		default:
			return nil, false
		}
	}
	return res, true
}

func parseWGAddressList(raw string) ([]string, bool) {
	var result []string
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if addr, err := netip.ParseAddr(part); err == nil {
			result = append(result, netip.PrefixFrom(addr, addr.BitLen()).String())
			continue
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, false
		}
		result = append(result, prefix.String())
	}
	return result, len(result) > 0
}

func clashWireGuard(o, raw map[string]any) string {
	addrs := []string{}
	for _, key := range []string{"ip", "ipv6"} {
		if v, ok := raw[key]; ok {
			text, valid := v.(string)
			if !valid {
				return "WireGuard 本地地址无效"
			}
			parsed, ok := parseWGAddressList(text)
			if !ok {
				return "WireGuard 本地地址无效"
			}
			addrs = append(addrs, parsed...)
		}
	}
	if len(addrs) == 0 {
		return "WireGuard 缺少本地地址"
	}
	o["local_address"] = addrs
	for key, field := range map[string]string{
		"private-key":          "private_key",
		"public-key":           "peer_public_key",
		"pre-shared-key":       "pre_shared_key",
		"mtu":                  "mtu",
		"persistent-keepalive": "persistent_keepalive_interval",
		"workers":              "workers",
	} {
		if v, exists := raw[key]; exists {
			o[field] = v
		}
	}
	if v, exists := raw["reserved"]; exists {
		res, ok := decodeWGReserved(v)
		if !ok {
			return "WireGuard reserved 参数无效"
		}
		o["reserved"] = res
	}
	if v, exists := raw["peers"]; exists {
		return clashWireGuardPeers(o, v)
	}
	return ""
}

func clashWireGuardPeers(o map[string]any, rawPeers any) string {
	list, ok := rawPeers.([]any)
	if !ok || len(list) == 0 || len(list) > 16 {
		return "WireGuard peers 参数无效"
	}
	peers := make([]any, 0, len(list))
	for _, item := range list {
		peer, reason := normalizeClashWGPeer(item)
		if reason != "" {
			return reason
		}
		peers = append(peers, peer)
	}
	o["peers"] = peers
	first := peers[0].(map[string]any)
	if o["server"] == nil || o["server"] == "" {
		o["server"] = first["address"]
	}
	if o["server_port"] == nil {
		o["server_port"] = first["port"]
	}
	if o["peer_public_key"] == nil || o["peer_public_key"] == "" {
		o["peer_public_key"] = first["public_key"]
	}
	return ""
}

func normalizeClashWGPeer(item any) (map[string]any, string) {
	raw, ok := item.(map[string]any)
	if !ok {
		return nil, "WireGuard 对端配置无效"
	}
	known := []string{"server", "port", "public-key", "pre-shared-key", "allowed-ips", "reserved", "persistent-keepalive"}
	for key := range raw {
		if !containsKey(known, key) {
			return nil, "WireGuard 对端含暂不支持的字段"
		}
	}
	cp := map[string]any{}
	for src, dst := range map[string]string{
		"server": "address", "port": "port", "public-key": "public_key",
		"pre-shared-key": "pre_shared_key", "allowed-ips": "allowed_ips",
		"persistent-keepalive": "persistent_keepalive_interval",
	} {
		if v, ok := raw[src]; ok {
			cp[dst] = v
		}
	}
	if v, ok := raw["reserved"]; ok {
		res, valid := decodeWGReserved(v)
		if !valid {
			return nil, "WireGuard reserved 参数无效"
		}
		cp["reserved"] = res
	}
	return cp, ""
}

func singboxWireGuardEndpoint(raw map[string]any) (draft, string) {
	known := []string{"type", "tag", "address", "private_key", "mtu", "workers", "peers", "detour"}
	for key := range raw {
		if !containsKey(known, key) {
			return draft{}, "WireGuard 端点含暂不支持的字段"
		}
	}
	peers, ok := raw["peers"].([]any)
	if !ok || len(peers) == 0 || len(peers) > 16 {
		return draft{}, "WireGuard 端点必须包含有效的对端配置"
	}
	return buildWireGuardEndpointDraft(raw, peers)
}

func normalizeWGPeers(peers []any) ([]any, string) {
	peerKnown := []string{"address", "port", "public_key", "pre_shared_key", "allowed_ips", "reserved", "persistent_keepalive_interval"}
	out := make([]any, 0, len(peers))
	for _, item := range peers {
		peer, ok := item.(map[string]any)
		if !ok {
			return nil, "WireGuard 对端配置无效"
		}
		cp := map[string]any{}
		for key, val := range peer {
			if !containsKey(peerKnown, key) {
				return nil, "WireGuard 对端含暂不支持的字段"
			}
			if key == "reserved" {
				res, valid := decodeWGReserved(val)
				if !valid {
					return nil, "WireGuard reserved 参数无效"
				}
				cp[key] = res
				continue
			}
			cp[key] = val
		}
		out = append(out, cp)
	}
	return out, ""
}

func buildWireGuardEndpointDraft(raw map[string]any, peers []any) (draft, string) {
	normalizedPeers, reason := normalizeWGPeers(peers)
	if reason != "" {
		return draft{}, reason
	}
	first := normalizedPeers[0].(map[string]any)
	detour, reason := parseDetourField(raw["detour"])
	if reason != "" {
		return draft{}, reason
	}
	o := map[string]any{
		"type":            "wireguard",
		"server":          first["address"],
		"server_port":     first["port"],
		"local_address":   raw["address"],
		"private_key":     raw["private_key"],
		"peer_public_key": first["public_key"],
	}
	for _, k := range []string{"pre_shared_key", "reserved", "persistent_keepalive_interval"} {
		if v, ok := first[k]; ok {
			o[k] = v
		}
	}
	for _, k := range []string{"mtu", "workers"} {
		if v, ok := raw[k]; ok {
			o[k] = v
		}
	}
	if len(normalizedPeers) > 1 || !defaultWGAllowedIPs(first["allowed_ips"]) {
		o["peers"] = normalizedPeers
	}
	name, _ := raw["tag"].(string)
	return draft{name: name, detour: detour, outbound: o}, ""
}

func defaultWGAllowedIPs(value any) bool {
	items, ok := value.([]any)
	return ok && len(items) == 2 && items[0] == "0.0.0.0/0" && items[1] == "::/0"
}

func exportWireGuardURI(u *url.URL, q url.Values, o map[string]any) error {
	if !onlyKeys(o, "type server server_port private_key peer_public_key local_address pre_shared_key reserved mtu persistent_keepalive_interval") {
		return errors.New("WireGuard options cannot be represented completely as a URI; export JSON instead")
	}
	u.User = url.User(scalar(o["private_key"]))
	q.Set("publickey", scalar(o["peer_public_key"]))
	addrs, ok := o["local_address"].([]any)
	if !ok || len(addrs) == 0 {
		return errors.New("WireGuard 缺少本地地址")
	}
	items := make([]string, 0, len(addrs))
	for _, a := range addrs {
		items = append(items, scalar(a))
	}
	q.Set("address", strings.Join(items, ","))
	if psk, ok := o["pre_shared_key"]; ok {
		q.Set("presharedkey", scalar(psk))
	}
	if mtu, ok := o["mtu"]; ok {
		q.Set("mtu", scalar(mtu))
	}
	if keepalive, ok := o["persistent_keepalive_interval"]; ok {
		q.Set("keepalive", scalar(keepalive))
	}
	if res, ok := o["reserved"].([]any); ok && len(res) == 3 {
		q.Set("reserved", scalar(res[0])+","+scalar(res[1])+","+scalar(res[2]))
	}
	return nil
}

func exportWireGuardClash(r, o map[string]any) error {
	r["private-key"] = o["private_key"]
	r["public-key"] = o["peer_public_key"]
	if v, ok := o["pre_shared_key"]; ok {
		r["pre-shared-key"] = v
	}
	if v, ok := o["mtu"]; ok {
		r["mtu"] = v
	}
	if v, ok := o["persistent_keepalive_interval"]; ok {
		r["persistent-keepalive"] = v
	}
	if v, ok := o["workers"]; ok {
		r["workers"] = v
	}
	if v, ok := o["reserved"]; ok {
		r["reserved"] = v
	}
	if peers, ok := o["peers"].([]any); ok && len(peers) > 0 {
		r["peers"] = exportClashWGPeers(peers)
	}
	addrs, _ := o["local_address"].([]any)
	for _, item := range addrs {
		prefix, err := netip.ParsePrefix(scalar(item))
		if err != nil {
			return errors.New("WireGuard 地址无效")
		}
		key := "ip"
		if prefix.Addr().Is6() {
			key = "ipv6"
		}
		if _, exists := r[key]; exists {
			return errors.New("Clash 仅支持单个 IPv4/IPv6 地址，请使用 sing-box JSON")
		}
		r[key] = prefix.String()
	}
	return nil
}

func exportClashWGPeers(peers []any) []any {
	out := make([]any, 0, len(peers))
	for _, item := range peers {
		p, ok := item.(map[string]any)
		if !ok {
			continue
		}
		cp := map[string]any{}
		for src, dst := range map[string]string{
			"address": "server", "port": "port", "public_key": "public-key",
			"pre_shared_key": "pre-shared-key", "allowed_ips": "allowed-ips",
			"reserved": "reserved", "persistent_keepalive_interval": "persistent-keepalive",
		} {
			if v, ok := p[src]; ok {
				cp[dst] = v
			}
		}
		out = append(out, cp)
	}
	return out
}

func exportWireGuardSingbox(o map[string]any, name, detour string) map[string]any {
	var peers []any
	if rawPeers, ok := o["peers"].([]any); ok && len(rawPeers) > 0 {
		peers = rawPeers
	} else {
		peer := map[string]any{
			"address":     o["server"],
			"port":        o["server_port"],
			"public_key":  o["peer_public_key"],
			"allowed_ips": []string{"0.0.0.0/0", "::/0"},
		}
		if v, ok := o["pre_shared_key"]; ok {
			peer["pre_shared_key"] = v
		}
		if v, ok := o["reserved"]; ok {
			peer["reserved"] = v
		}
		if v, ok := o["persistent_keepalive_interval"]; ok {
			peer["persistent_keepalive_interval"] = v
		}
		peers = []any{peer}
	}
	ep := map[string]any{
		"type":        "wireguard",
		"tag":         name,
		"address":     o["local_address"],
		"private_key": o["private_key"],
		"peers":       peers,
	}
	if v, ok := o["workers"]; ok {
		ep["workers"] = v
	}
	if v, ok := o["mtu"]; ok {
		ep["mtu"] = v
	}
	if detour != "" {
		ep["detour"] = detour
	}
	return ep
}
