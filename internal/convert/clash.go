package convert

import (
	"strconv"
	"strings"
	"unicode"
)

func clashDraft(raw map[string]any) (draft, string) {
	if reason := validateClashKeys(raw); reason != "" {
		return draft{}, reason
	}
	kind := clashKind(raw["type"])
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

func validateClashKeys(raw map[string]any) string {
	known := strings.Fields("name type server port uuid username password version psk userkey reuse obfs-opts flow encryption packet-encoding cipher alterId tls skip-cert-verify servername sni alpn client-fingerprint reality-opts ech-opts tls-fragment network ws-opts ws-path ws-headers grpc-opts h2-opts http-opts httpupgrade-opts xhttp-opts splithttp-opts udp udp-over-tcp udp-over-tcp-version plugin plugin-opts smux tfo mptcp ip-version congestion-controller udp-relay-mode zero-rtt-handshake reduce-rtt disable-sni heartbeat heartbeat-interval idle-session-check-interval idle-session-timeout min-idle-session ip ipv6 private-key public-key pre-shared-key reserved mtu persistent-keepalive workers peers dialer-proxy")
	if clashKind(raw["type"]) == "hysteria2" {
		known = append(known, strings.Fields("ports mport obfs obfs-password gecko-min-packet-size gecko-max-packet-size up down upmbps downmbps")...)
		known = append(known, hysteriaOptionKeys...)
	}
	for key := range raw {
		if !containsKey(known, key) {
			return "节点含当前不支持的 Clash 字段"
		}
	}
	return ""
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
	if kind == "hy2" {
		return "hysteria2"
	}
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
		"flow": "vless", "encryption": "vless",
		"congestion-controller": "tuic", "udp-relay-mode": "tuic", "zero-rtt-handshake": "tuic", "reduce-rtt": "tuic", "heartbeat": "tuic", "heartbeat-interval": "tuic",
		"idle-session-check-interval": "anytls", "idle-session-timeout": "anytls", "min-idle-session": "anytls",
		"psk": "snell", "userkey": "snell", "reuse": "snell", "obfs-opts": "snell",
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
		if enc, ok := raw["encryption"].(string); ok && enc != "" && enc != "none" {
			o["encryption"] = enc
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
	case "anytls":
		return clashAnyTLSExtras(o, raw)
	case "shadowtls":
		return clashShadowTLSExtras(o, raw)
	case "snell":
		return clashSnellExtras(o, raw)
	}
	return ""
}

func clashShadowTLSExtras(o, raw map[string]any) string {
	if ver, ok := raw["version"]; ok {
		o["version"] = ver
	}
	return ""
}

func clashSnellExtras(o, raw map[string]any) string {
	for _, key := range []string{"version", "psk", "userkey", "reuse"} {
		if value, ok := raw[key]; ok {
			o[key] = value
		}
	}
	if optsRaw, exists := raw["obfs-opts"]; exists {
		opts, ok := optsRaw.(map[string]any)
		if !ok {
			return "Snell obfs-opts 参数无效"
		}
		if mode, ok := opts["mode"]; ok {
			o["obfs_mode"] = mode
		}
		if host, ok := opts["host"]; ok {
			o["obfs_host"] = host
		}
	}
	return ""
}

func clashAnyTLSExtras(o, raw map[string]any) string {
	for key, field := range map[string]string{
		"idle-session-check-interval": "idle_session_check_interval",
		"idle-session-timeout":        "idle_session_timeout",
	} {
		if value, ok := raw[key]; ok {
			dur, valid := normalizeSecondsOrDuration(value)
			if !valid {
				return "AnyTLS 会话时长参数无效"
			}
			o[field] = dur
		}
	}
	if value, ok := raw["min-idle-session"]; ok {
		o["min_idle_session"] = value
	}
	return ""
}

func normalizeSecondsOrDuration(raw any) (string, bool) {
	switch v := raw.(type) {
	case int:
		return strconv.Itoa(v) + "s", v > 0
	case int64:
		return strconv.FormatInt(v, 10) + "s", v > 0
	case float64:
		return strconv.Itoa(int(v)) + "s", v > 0 && float64(int(v)) == v
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return "", false
		}
		if n, err := strconv.Atoi(s); err == nil {
			return strconv.Itoa(n) + "s", n > 0
		}
		return s, true
	}
	return "", false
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
	enabled := kind == "trojan" || kind == "hysteria2" || kind == "tuic" || kind == "anytls" || kind == "shadowtls"
	if value, exists := raw["tls"]; exists {
		flag, ok := value.(bool)
		if !ok {
			return "Clash TLS 参数无效"
		}
		enabled = flag
	}
	if !enabled {
		if _, exists := raw["ech-opts"]; exists {
			return "TLS 未启用但提供了 ECH 参数"
		}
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
		return clashECH(tls, echRaw)
	}
	return ""
}

func clashECH(tls map[string]any, raw any) string {
	opts, ok := raw.(map[string]any)
	if !ok || len(opts) == 0 {
		return "Clash ECH 参数无效"
	}
	ech := map[string]any{"enabled": true}
	for key, value := range opts {
		switch key {
		case "enable":
			enabled, ok := value.(bool)
			if !ok {
				return "Clash ECH 开关无效"
			}
			ech["enabled"] = enabled
		case "config":
			// SanitizeOutbound validates and normalizes the inline config for every source.
			ech["config"] = value
		default:
			return "Clash ECH 含不支持的字段"
		}
	}
	tls["ech"] = ech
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
		transport, reason := clashXHTTPTransport(raw)
		if reason != "" {
			return reason
		}
		o["transport"] = transport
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
