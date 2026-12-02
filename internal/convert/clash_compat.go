package convert

import (
	"fmt"
	"sort"
	"strings"
)

func clashDialerOptions(o, raw map[string]any) string {
	for key, field := range map[string]string{"tfo": "tcp_fast_open", "mptcp": "tcp_multi_path"} {
		if v, exists := raw[key]; exists {
			flag, ok := v.(bool)
			if !ok {
				return "Clash 拨号参数无效"
			}
			if flag {
				o[field] = true
			}
		}
	}
	if v, exists := raw["ip-version"]; exists {
		text, ok := v.(string)
		if !ok {
			return "Clash ip-version 参数无效"
		}
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "", "dual":
		case "ipv4":
			o["domain_strategy"] = "ipv4_only"
		case "ipv6":
			o["domain_strategy"] = "ipv6_only"
		case "ipv4-prefer":
			o["domain_strategy"] = "prefer_ipv4"
		case "ipv6-prefer":
			o["domain_strategy"] = "prefer_ipv6"
		default:
			return "Clash ip-version 参数无效"
		}
	}
	return ""
}

func clashSmux(o, raw map[string]any) string {
	val, exists := raw["smux"]
	if !exists {
		return ""
	}
	smux, ok := val.(map[string]any)
	if !ok {
		return "Clash smux 参数无效"
	}
	enabled, _ := smux["enabled"].(bool)
	if !enabled {
		return ""
	}
	mux := map[string]any{"enabled": true}
	for k, dst := range map[string]string{
		"protocol": "protocol", "max-connections": "max_connections",
		"min-streams": "min_streams", "max-streams": "max_streams", "padding": "padding",
	} {
		if v, ok := smux[k]; ok {
			mux[dst] = v
		}
	}
	if brutal, ok := smux["brutal-opts"].(map[string]any); ok {
		b := map[string]any{}
		if en, ok := brutal["enabled"].(bool); ok {
			b["enabled"] = en
		}
		if up, ok := parseBandwidthMbps(brutal["up"]); ok {
			b["up_mbps"] = up
		}
		if down, ok := parseBandwidthMbps(brutal["down"]); ok {
			b["down_mbps"] = down
		}
		if len(b) > 0 {
			mux["brutal"] = b
		}
	}
	o["multiplex"] = mux
	return ""
}

func clashShadowsocksExtras(o, raw map[string]any) string {
	if uot, exists := raw["udp-over-tcp"]; exists {
		flag, ok := uot.(bool)
		if !ok {
			return "Shadowsocks udp-over-tcp 参数无效"
		}
		if flag {
			if ver, ok := raw["udp-over-tcp-version"]; ok {
				o["udp_over_tcp"] = map[string]any{"enabled": true, "version": ver}
			} else {
				o["udp_over_tcp"] = true
			}
		}
	}
	pluginRaw, hasPlugin := raw["plugin"]
	if !hasPlugin {
		return ""
	}
	name, ok := pluginRaw.(string)
	if !ok || strings.TrimSpace(name) == "" {
		return "Shadowsocks 插件参数无效"
	}
	plugin, _, reason := parseSSPluginParam(name)
	if reason != "" {
		return reason
	}
	o["plugin"] = plugin
	if optsRaw, ok := raw["plugin-opts"]; ok {
		opts, reason := formatClashSSPluginOpts(plugin, optsRaw)
		if reason != "" {
			return reason
		}
		if opts != "" {
			o["plugin_opts"] = opts
		}
	}
	return ""
}

func formatClashSSPluginOpts(plugin string, raw any) (string, string) {
	if s, ok := raw.(string); ok {
		return strings.TrimSpace(s), ""
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return "", "Shadowsocks plugin-opts 参数无效"
	}
	var pairs []string
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := m[k]
		if plugin == "obfs-local" {
			if k == "mode" {
				pairs = append(pairs, fmt.Sprintf("obfs=%v", v))
				continue
			}
			if k == "host" {
				pairs = append(pairs, fmt.Sprintf("obfs-host=%v", v))
				continue
			}
		}
		if b, isBool := v.(bool); isBool {
			if b {
				pairs = append(pairs, k)
			}
			continue
		}
		pairs = append(pairs, fmt.Sprintf("%s=%v", k, v))
	}
	return strings.Join(pairs, ";"), ""
}

func clashHysteriaExtras(o, raw map[string]any) string {
	if obfs, ok := raw["obfs"]; ok {
		o["obfs"] = map[string]any{"type": obfs, "password": raw["obfs-password"]}
	}
	for key, field := range map[string]string{"up": "up_mbps", "down": "down_mbps"} {
		if value, ok := raw[key]; ok {
			mbps, valid := parseBandwidthMbps(value)
			if !valid {
				return "Hysteria2 带宽参数无效"
			}
			o[field] = mbps
		}
	}
	if portsRaw, ok := raw["ports"]; ok {
		portsStr := fmt.Sprintf("%v", portsRaw)
		ports, valid := parseHysteriaPorts(portsStr)
		if !valid {
			return "Hysteria2 端口跳跃参数无效"
		}
		o["server_ports"] = ports
	}
	if hopRaw, ok := raw["hop-interval"]; ok {
		dur, valid := normalizeHopInterval(hopRaw)
		if !valid {
			return "Hysteria2 端口跳跃间隔无效"
		}
		o["hop_interval"] = dur
	}
	if hopMax, ok := raw["hop-interval-max"]; ok {
		dur, valid := normalizeHopInterval(hopMax)
		if !valid {
			return "Hysteria2 端口跳跃最大间隔无效"
		}
		o["hop_interval_max"] = dur
	}
	if bbr, ok := raw["bbr-profile"]; ok {
		o["bbr_profile"] = bbr
	}
	if dcp, ok := raw["disable-chrome-parrot"]; ok {
		o["disable_chrome_parrot"] = dcp
	}
	return ""
}

func clashWSTransport(raw map[string]any) (map[string]any, string) {
	transport := map[string]any{"type": "ws", "path": "/"}
	if p, ok := raw["ws-path"].(string); ok && p != "" {
		transport["path"] = p
	}
	if h, ok := raw["ws-headers"].(map[string]any); ok {
		transport["headers"] = h
	}
	if value, exists := raw["ws-opts"]; exists {
		options, ok := value.(map[string]any)
		if !ok {
			return nil, "WebSocket 参数无效"
		}
		for key, val := range options {
			switch key {
			case "path", "headers":
				transport[key] = val
			case "max-early-data":
				transport["max_early_data"] = val
			case "early-data-header-name":
				transport["early_data_header_name"] = val
			case "v2ray-http-upgrade", "v2ray-http-upgrade-fast-open":
				if key == "v2ray-http-upgrade" {
					if b, ok := val.(bool); ok && b {
						transport["type"] = "httpupgrade"
					}
				}
			default:
				return nil, "WebSocket 含不支持的字段"
			}
		}
	}
	if p, ok := transport["path"].(string); ok && transport["type"] == "ws" {
		cleanPath, ed, errReason := splitWSEarlyData(p)
		if errReason != "" {
			return nil, errReason
		}
		transport["path"] = cleanPath
		if ed > 0 && transport["max_early_data"] == nil {
			transport["max_early_data"] = ed
			if transport["early_data_header_name"] == nil {
				transport["early_data_header_name"] = "Sec-WebSocket-Protocol"
			}
		}
	}
	return transport, ""
}

func clashHTTPTransport(network string, raw map[string]any) (map[string]any, string) {
	if network == "httpupgrade" {
		transport := map[string]any{"type": "httpupgrade", "path": "/"}
		opts, _ := raw["httpupgrade-opts"].(map[string]any)
		if opts == nil {
			opts, _ = raw["ws-opts"].(map[string]any)
		}
		if opts != nil {
			if p, ok := opts["path"]; ok {
				transport["path"] = p
			}
			if h, ok := opts["host"]; ok {
				transport["host"] = h
			}
			if hdrs, ok := opts["headers"]; ok {
				transport["headers"] = hdrs
			}
		}
		return transport, ""
	}
	transport := map[string]any{"type": "http", "path": "/"}
	opts, _ := raw["h2-opts"].(map[string]any)
	if opts == nil {
		opts, _ = raw["http-opts"].(map[string]any)
	}
	if opts != nil {
		if p, ok := opts["path"]; ok {
			if list, isList := p.([]any); isList && len(list) > 0 {
				transport["path"] = list[0]
			} else {
				transport["path"] = p
			}
		}
		if h, ok := opts["host"]; ok {
			transport["host"] = h
		}
		if m, ok := opts["method"]; ok {
			transport["method"] = m
		}
		if hdrs, ok := opts["headers"]; ok {
			transport["headers"] = hdrs
		}
	}
	return transport, ""
}

func clashXHTTPTransport(raw map[string]any) (map[string]any, string) {
	transport := map[string]any{"type": "xhttp", "path": "/"}
	opts, _ := raw["xhttp-opts"].(map[string]any)
	if opts == nil {
		opts, _ = raw["splithttp-opts"].(map[string]any)
	}
	if opts == nil {
		return transport, ""
	}
	for key, val := range opts {
		switch key {
		case "path", "host", "mode", "headers":
			transport[key] = val
		case "no-grpc-header":
			transport["no_grpc_header"] = val
		case "sc-max-each-post-bytes":
			transport["sc_max_each_post_bytes"] = fmt.Sprintf("%v", val)
		case "sc-min-posts-interval-ms":
			transport["sc_min_posts_interval_ms"] = fmt.Sprintf("%v", val)
		}
	}
	return transport, ""
}
