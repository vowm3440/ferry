package convert

import (
	"strconv"
	"strings"
	"unicode"
)

func clashDraft(raw map[string]any) (draft, string) {
	kind := clashKind(raw["type"])
	known := strings.Fields("name type server port ports hop-interval uuid username password flow packet-encoding cipher alterId tls skip-cert-verify servername sni alpn client-fingerprint reality-opts ech-opts tls-fragment network ws-opts ws-path ws-headers grpc-opts h2-opts http-opts httpupgrade-opts udp udp-over-tcp udp-over-tcp-version plugin plugin-opts smux tfo mptcp ip-version obfs obfs-password up down congestion-controller udp-relay-mode zero-rtt-handshake reduce-rtt disable-sni heartbeat heartbeat-interval ip ipv6 private-key public-key pre-shared-key reserved mtu persistent-keepalive workers peers dialer-proxy")
	for key := range raw {
		if !containsKey(known, key) {
			return draft{}, "节点含当前不支持的 Clash 字段"
		}
	}
	o := map[string]any{"type": kind, "server": raw["server"]}
	if port, exists := raw["port"]; exists {
		o["server_port"] = port
	}
	for _, key := range []string{"uuid", "username", "password"} {
		if value, exists := raw[key]; exists {
			o[key] = value
		}
	}
	if kind == "socks" {
		o["version"] = "5"
	}
	if value, exists := raw["cipher"]; exists {
		key := "method"
		if kind == "vmess" {
			key = "security"
		}
		o[key] = value
	}
	if value, exists := raw["alterId"]; exists {
		o["alter_id"] = value
	}
	for _, fn := range []func() string{
		func() string { return clashUDP(o, raw) },
		func() string { return clashDialerOptions(o, raw) },
		func() string { return clashTLS(o, raw, kind) },
		func() string { return clashTransport(o, raw) },
		func() string { return clashSmux(o, raw) },
		func() string { return clashExtras(o, raw, kind) },
	} {
		if reason := fn(); reason != "" {
			return draft{}, reason
		}
	}
	detour, reason := parseDetourField(raw["dialer-proxy"])
	if reason != "" {
		return draft{}, reason
	}
	name, _ := raw["name"].(string)
	return draft{name: name, detour: detour, outbound: o}, ""
}

func clashUDP(o, raw map[string]any) string {
	udp, exists := raw["udp"]
	if !exists {
		return ""
	}
	enabled, ok := udp.(bool)
	if !ok {
		return "Clash UDP 参数无效"
	}
	if !enabled {
		o["network"] = "tcp"
	}
	return ""
}

func clashKind(value any) string {
	kind, _ := value.(string)
	if kind == "ss" {
		return "shadowsocks"
	}
	if kind == "socks5" {
		return "socks"
	}
	return kind
}

func clashExtras(o, raw map[string]any, kind string) string {
	for key, required := range map[string]string{
		"flow": "vless",
		"obfs": "hysteria2", "obfs-password": "hysteria2", "up": "hysteria2", "down": "hysteria2", "ports": "hysteria2", "hop-interval": "hysteria2",
		"congestion-controller": "tuic", "udp-relay-mode": "tuic", "zero-rtt-handshake": "tuic", "reduce-rtt": "tuic", "heartbeat": "tuic", "heartbeat-interval": "tuic",
		"ip": "wireguard", "ipv6": "wireguard", "private-key": "wireguard", "public-key": "wireguard",
		"pre-shared-key": "wireguard", "reserved": "wireguard", "mtu": "wireguard", "persistent-keepalive": "wireguard", "workers": "wireguard", "peers": "wireguard",
	} {
		if _, exists := raw[key]; exists && kind != required {
			return "节点含不适用于此协议的参数"
		}
	}
	if kind == "vless" || kind == "vmess" {
		if pe, ok := raw["packet-encoding"]; ok {
			o["packet_encoding"] = pe
		}
	}
	if kind == "vless" {
		if flow, ok := raw["flow"]; ok {
			o["flow"] = flow
		}
	}
	switch kind {
	case "shadowsocks":
		return clashShadowsocksExtras(o, raw)
	case "wireguard":
		return clashWireGuard(o, raw)
	case "hysteria2":
		return clashHysteriaExtras(o, raw)
	case "tuic":
		return clashTUICExtras(o, raw)
	}
	return ""
}

func clashTUICExtras(o, raw map[string]any) string {
	for key, field := range map[string]string{
		"congestion-controller": "congestion_control",
		"udp-relay-mode":        "udp_relay_mode",
		"zero-rtt-handshake":    "zero_rtt_handshake",
		"reduce-rtt":            "zero_rtt_handshake",
		"heartbeat":             "heartbeat",
	} {
		if value, ok := raw[key]; ok {
			o[field] = value
		}
	}
	if value, ok := raw["heartbeat-interval"]; ok {
		if ms, ok := asPositiveInt(value); ok {
			sec := max(1, (ms+999)/1000)
			o["heartbeat"] = strconv.Itoa(sec) + "s"
		} else {
			return "Clash TUIC 心跳间隔无效"
		}
	}
	return ""
}

func asPositiveInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, n > 0
	case int64:
		return int(n), n > 0
	case float64:
		return int(n), n > 0 && float64(int(n)) == n
	}
	return 0, false
}

func clashTLS(o, raw map[string]any, kind string) string {
	enabled := kind == "trojan" || kind == "hysteria2" || kind == "tuic" || kind == "anytls"
	if value, exists := raw["tls"]; exists {
		flag, ok := value.(bool)
		if !ok {
			return "Clash TLS 参数无效"
		}
		enabled = flag
	}
	if !enabled {
		if raw["reality-opts"] != nil {
			return "TLS 未启用但提供了 Reality 参数"
		}
		return ""
	}
	tls := map[string]any{"enabled": true}
	if reason := clashTLSFields(tls, raw); reason != "" {
		return reason
	}
	if value, exists := raw["client-fingerprint"]; exists {
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": value}
	}
	if value, exists := raw["reality-opts"]; exists {
		if reason := clashReality(tls, value); reason != "" {
			return reason
		}
	}
	o["tls"] = tls
	return ""
}

func clashReality(tls map[string]any, raw any) string {
	reality, ok := raw.(map[string]any)
	if !ok {
		return "Clash Reality 参数无效"
	}
	for key, val := range reality {
		switch key {
		case "public-key", "short-id":
		case "spider-x":
			spx, ok := val.(string)
			if !ok || len(spx) > 2048 || strings.ContainsFunc(spx, unicode.IsControl) {
				return "Clash Reality spider-x 参数无效"
			}
		default:
			return "Clash Reality 含不支持的字段"
		}
	}
	mapped := map[string]any{"enabled": true, "public_key": reality["public-key"]}
	if pk, ok := reality["public-key"].(string); ok {
		mapped["public_key"] = normalizeRealityKey(pk)
	}
	if id, ok := reality["short-id"]; ok {
		if text, isStr := id.(string); isStr {
			id = normalizeRealityShortID(text)
		}
		mapped["short_id"] = id
	}
	tls["reality"] = mapped
	if tls["utls"] == nil {
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": "chrome"}
	}
	return ""
}

func clashTLSFields(tls, raw map[string]any) string {
	for key, field := range map[string]string{"servername": "server_name", "sni": "server_name", "skip-cert-verify": "insecure", "disable-sni": "disable_sni", "tls-fragment": "fragment"} {
		value, exists := raw[key]
		if !exists {
			continue
		}
		if field == "insecure" || field == "disable_sni" || field == "fragment" {
			if _, ok := value.(bool); !ok {
				return "Clash TLS 布尔参数无效"
			}
		} else {
			if _, ok := value.(string); !ok {
				return "Clash TLS 服务器名称无效"
			}
		}
		if old, ok := tls[field]; ok && old != value {
			return "Clash TLS 参数冲突"
		}
		tls[field] = value
	}
	if alpn, exists := raw["alpn"]; exists {
		switch v := alpn.(type) {
		case []any:
			tls["alpn"] = v
		case string:
			if v != "" {
				tls["alpn"] = strings.Split(v, ",")
			}
		default:
			return "Clash ALPN 参数无效"
		}
	}
	if echRaw, exists := raw["ech-opts"]; exists {
		if ech, ok := echRaw.(map[string]any); ok {
			mapped := map[string]any{}
			if en, ok := ech["enable"].(bool); ok {
				mapped["enabled"] = en
			}
			if cfg, ok := ech["config"].(string); ok && cfg != "" {
				mapped["config"] = []string{cfg}
			} else if cfgList, ok := ech["config"].([]any); ok {
				mapped["config"] = cfgList
			}
			if len(mapped) > 0 {
				tls["ech"] = mapped
			}
		}
	}
	return ""
}

func clashTransport(o, raw map[string]any) string {
	network, _ := raw["network"].(string)
	if value, exists := raw["network"]; exists {
		if _, ok := value.(string); !ok {
			return "传输类型无效"
		}
	}
	if network == "ws" && raw["grpc-opts"] != nil || network == "grpc" && raw["ws-opts"] != nil {
		return "传输类型与参数不匹配"
	}
	switch network {
	case "", "tcp":
		if raw["ws-opts"] != nil || raw["grpc-opts"] != nil {
			return "传输类型与参数不匹配"
		}
	case "ws":
		transport, reason := clashWSTransport(raw)
		if reason != "" {
			return reason
		}
		o["transport"] = transport
	case "httpupgrade", "h2", "http":
		transport, reason := clashHTTPTransport(network, raw)
		if reason != "" {
			return reason
		}
		o["transport"] = transport
	case "quic":
		o["transport"] = map[string]any{"type": "quic"}
	case "grpc":
		transport, reason := clashGRPCTransport(raw)
		if reason != "" {
			return reason
		}
		o["transport"] = transport
	case "xhttp", "splithttp":
		return "暂不支持 XHTTP/SplitHTTP 传输（当前 sing-box 1.14 内核未内置）"
	default:
		return "当前不支持此 Clash 传输类型"
	}
	return ""
}

func clashGRPCTransport(raw map[string]any) (map[string]any, string) {
	transport := map[string]any{"type": "grpc"}
	value, exists := raw["grpc-opts"]
	if !exists {
		return transport, ""
	}
	options, ok := value.(map[string]any)
	if !ok {
		return nil, "gRPC 参数无效"
	}
	for key, val := range options {
		if key != "grpc-service-name" {
			return nil, "gRPC 含不支持的字段"
		}
		transport["service_name"] = val
	}
	return transport, ""
}
