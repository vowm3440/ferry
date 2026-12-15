package convert

import (
	"errors"
	"net"
	"strconv"
	"strings"

	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"gopkg.in/yaml.v3"
)

func isOMHYClient(root *yaml.Node) bool {
	if len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return false
	}
	var server, auth bool
	fields := root.Content[0].Content
	for i := 0; i < len(fields); i += 2 {
		switch fields[i].Value {
		case "proxies", "outbounds", "endpoints", "servers":
			return false
		case "server":
			server = true
		case "auth":
			auth = true
		}
	}
	return server && auth
}

// Keep scalar credentials verbatim, including leading zeroes and boolean-like
// strings. A merge can silently override a key before the allowlist sees it.
func prepareOMHYYAML(n *yaml.Node) bool {
	if n.Kind != yaml.MappingNode {
		return true
	}
	for i := 0; i < len(n.Content); i += 2 {
		key, value := n.Content[i], n.Content[i+1]
		if key.ShortTag() != "!!str" || value.ShortTag() == "!!null" || !prepareOMHYYAML(value) {
			return false
		}
		switch key.Value {
		case "auth", "password", "server", "sni", "pinSHA256":
			if value.Kind != yaml.ScalarNode || value.ShortTag() == "!!binary" {
				return false
			}
			value.Tag = "!!str"
		}
	}
	return true
}

func parseOMHYClient(root *yaml.Node) (Result, error) {
	var doc map[string]any
	if !prepareOMHYYAML(root.Content[0]) || root.Decode(&doc) != nil {
		return Result{}, errors.New("oh-my-hysteria 客户端字段无效或重复")
	}
	if !onlyKeys(doc, "server auth transport obfs tls quic congestion bandwidth fastOpen lazy") {
		return Result{}, errors.New("oh-my-hysteria 客户端含不安全或不支持的字段，不能导入本地监听、转发或系统设置")
	}
	tls := map[string]any{"enabled": true}
	o := map[string]any{"type": "oh-my-hysteria", "password": doc["auth"], "tls": tls}
	if !applyOMHYServer(o, doc["server"]) || !applyOMHYTransport(o, doc["transport"]) {
		return Result{}, errors.New("oh-my-hysteria 服务器或 UDP 端口跳跃设置无效")
	}
	if !applyOMHYSections(o, tls, doc) || !applyOMHYYAMLObfs(o, doc["obfs"]) {
		return Result{}, errors.New("oh-my-hysteria 客户端含不安全或不支持的配置，禁止证书路径、私钥和套接字设置")
	}
	if v, ok := doc["fastOpen"]; ok {
		o["fast_open"] = v
	}
	node, reason := finish(draft{outbound: o})
	if reason != "" {
		return Result{}, errors.New(reason)
	}
	r := Result{Nodes: []spec.Node{node}}
	if v, ok := doc["lazy"]; ok {
		lazy, ok := v.(bool)
		if !ok {
			return Result{}, errors.New("oh-my-hysteria 的 lazy 必须为布尔值")
		}
		if !lazy {
			r.Warnings = append(r.Warnings, "oh-my-hysteria 辅核固定按需连接，已覆盖 lazy: false")
		}
	}
	return r, nil
}

func applyOMHYServer(o map[string]any, raw any) bool {
	addr, _ := raw.(string)
	if policy.Host(addr) {
		o["server"], o["server_port"] = addr, 443
		return true
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" || !policy.Host(host) || strings.ContainsAny(port, " \t\r\n") {
		return false
	}
	o["server"] = host
	return applyHysteriaPorts(o, port, nil)
}

func applyOMHYTransport(o map[string]any, raw any) bool {
	if raw == nil {
		return true
	}
	tr, ok := raw.(map[string]any)
	if !ok || !onlyKeys(tr, "type udp") || (tr["type"] != nil && tr["type"] != "udp") {
		return false
	}
	if tr["udp"] == nil {
		return true
	}
	udp, ok := tr["udp"].(map[string]any)
	if !ok || !onlyKeys(udp, "hopInterval minHopInterval maxHopInterval") {
		return false
	}
	if fixed, ok := udp["hopInterval"]; ok {
		o["hop_interval"] = fixed
		return len(udp) == 1
	}
	if len(udp) != 0 {
		o["hop_interval"], o["hop_interval_max"] = udp["minHopInterval"], udp["maxHopInterval"]
		return len(udp) == 2
	}
	return true
}

func applyOMHYSections(o, tls, doc map[string]any) bool {
	for name, fields := range map[string]map[string]string{
		"tls":        {"sni": "server_name", "insecure": "insecure", "pinSHA256": "pin_sha256", "mldsaCA": "mldsa_ca", "requireMLDSA": "require_mldsa", "ech": "ech"},
		"quic":       {"disableChromeParrot": "disable_chrome_parrot", "disablePathMTUDiscovery": "disable_path_mtu_discovery", "requirePQC": "require_pqc", "pqcGroup": "pqc_group"},
		"congestion": {"type": "congestion", "bbrProfile": "bbr_profile", "slowStart": "slow_start"},
		"bandwidth":  {"up": "up_mbps", "down": "down_mbps", "disableLossCompensation": "disable_loss_compensation"},
	} {
		if doc[name] == nil {
			continue
		}
		section, ok := doc[name].(map[string]any)
		if !ok {
			return false
		}
		for key, v := range section {
			field, ok := fields[key]
			if !ok {
				return false
			}
			if field == "up_mbps" || field == "down_mbps" {
				if v, ok = omhyBandwidth(v); !ok {
					return false
				}
			}
			if name == "tls" {
				tls[field] = v
			} else {
				o[field] = v
			}
		}
	}
	return true
}

// Upstream bandwidth strings are integer SI bit rates. The outbound stores
// whole Mbps, so reject fractional results and check bounds before scaling.
func omhyBandwidth(raw any) (int, bool) {
	s, ok := raw.(string)
	if !ok {
		return 0, false
	}
	s = strings.ToLower(strings.TrimSpace(s))
	i := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if i <= 0 {
		return 0, false
	}
	n, err := strconv.ParseUint(s[:i], 10, 64)
	if err != nil {
		return 0, false
	}
	var mult uint64 = 1
	switch strings.TrimSpace(s[i:]) {
	case "b", "bps":
		return int(n / 1000000), n%1000000 == 0 && n/1000000 <= 1000000
	case "k", "kb", "kbps":
		return int(n / 1000), n%1000 == 0 && n/1000 <= 1000000
	case "m", "mb", "mbps":
	case "g", "gb", "gbps":
		mult = 1000
	case "t", "tb", "tbps":
		mult = 1000000
	default:
		return 0, false
	}
	if n > 1000000/mult {
		return 0, false
	}
	return int(n * mult), true
}

func applyOMHYYAMLObfs(o map[string]any, raw any) bool {
	if raw == nil {
		return true
	}
	section, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	kind, ok := section["type"].(string)
	if !ok {
		return len(section) == 0
	}
	if kind == "plain" || kind == "" {
		return len(section) == 1
	}
	params, ok := section[kind].(map[string]any)
	if !ok || len(section) != 2 {
		return false
	}
	fields := map[string]string{
		"password": "password", "minPacketSize": "min_packet_size", "maxPacketSize": "max_packet_size", "fragmentation": "fragmentation",
		"paddingMax": "padding_max", "junkPackets": "junk_packets", "extraPorts": "extra_ports", "targetEntropy": "target_entropy",
	}
	obfs := map[string]any{"type": kind}
	for key, v := range params {
		field, ok := fields[key]
		if !ok {
			return false
		}
		obfs[field] = v
	}
	o["obfs"] = obfs
	return true
}
