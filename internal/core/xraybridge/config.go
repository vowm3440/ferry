// Package xraybridge manages an optional, SHA-256 pinned, OS-sandboxed local
// xray-core child process that bridges Xray-only protocols (XHTTP/SplitHTTP,
// VLESS-encryption) to authenticated loopback SOCKS5 endpoints for sing-box.
package xraybridge

import (
	"encoding/json"
	"errors"
	"ferry/internal/spec"
	"fmt"
	"strings"
)

// Endpoint describes one authenticated loopback SOCKS5 bridge target.
type Endpoint struct {
	NodeID   string
	Port     uint16
	Username string
	Password string
}

// BuildConfig builds a minimal, loopback-only Xray JSON configuration for the
// given bridged nodes. Credentials and config are piped over stdin, never disk.
func BuildConfig(nodes []spec.Node, endpoints []Endpoint) ([]byte, error) {
	if len(nodes) == 0 || len(nodes) != len(endpoints) {
		return nil, errors.New("Xray 桥接节点与端口数量不匹配")
	}
	inbounds := make([]map[string]any, 0, len(nodes))
	outbounds := make([]map[string]any, 0, len(nodes))
	rules := make([]map[string]any, 0, len(nodes))
	for i, node := range nodes {
		ep := endpoints[i]
		inTag := fmt.Sprintf("in-%d", i)
		outTag := fmt.Sprintf("out-%d", i)
		inbounds = append(inbounds, buildSocksInbound(inTag, ep))
		out, err := buildXrayOutbound(outTag, node)
		if err != nil {
			return nil, err
		}
		outbounds = append(outbounds, out)
		rules = append(rules, map[string]any{
			"type":        "field",
			"inboundTag":  []string{inTag},
			"outboundTag": outTag,
		})
	}
	cfg := map[string]any{
		"log":       map[string]any{"loglevel": "warning"},
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"routing":   map[string]any{"domainStrategy": "AsIs", "rules": rules},
	}
	return json.Marshal(cfg)
}

func buildSocksInbound(tag string, ep Endpoint) map[string]any {
	return map[string]any{
		"tag":      tag,
		"listen":   "127.0.0.1",
		"port":     ep.Port,
		"protocol": "socks",
		"settings": map[string]any{
			"auth": "password",
			"accounts": []map[string]string{
				{"user": ep.Username, "pass": ep.Password},
			},
			"udp": true,
		},
	}
}

func buildXrayOutbound(tag string, node spec.Node) (map[string]any, error) {
	var o map[string]any
	if err := json.Unmarshal(node.Outbound, &o); err != nil {
		return nil, errors.New("无法解析 Xray 桥接节点配置")
	}
	kind, _ := o["type"].(string)
	server, _ := o["server"].(string)
	port, _ := o["server_port"].(float64)
	settings, err := buildProtocolSettings(kind, server, int(port), o)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"tag":            tag,
		"protocol":       kind,
		"settings":       settings,
		"streamSettings": buildStreamSettings(o),
	}, nil
}

func buildProtocolSettings(kind, server string, port int, o map[string]any) (map[string]any, error) {
	switch kind {
	case "vless":
		enc, _ := o["encryption"].(string)
		if strings.TrimSpace(enc) == "" {
			enc = "none"
		}
		user := map[string]any{"id": o["uuid"], "encryption": enc}
		if flow, ok := o["flow"].(string); ok && flow != "" {
			user["flow"] = flow
		}
		return map[string]any{"vnext": []map[string]any{{"address": server, "port": port, "users": []map[string]any{user}}}}, nil
	case "vmess":
		sec, _ := o["security"].(string)
		if sec == "" {
			sec = "auto"
		}
		user := map[string]any{"id": o["uuid"], "security": sec}
		return map[string]any{"vnext": []map[string]any{{"address": server, "port": port, "users": []map[string]any{user}}}}, nil
	case "trojan":
		return map[string]any{"servers": []map[string]any{{"address": server, "port": port, "password": o["password"]}}}, nil
	default:
		return nil, fmt.Errorf("Xray 桥接暂不支持协议 %s", kind)
	}
}

func buildStreamSettings(o map[string]any) map[string]any {
	stream := map[string]any{"network": "tcp"}
	if tr, ok := o["transport"].(map[string]any); ok {
		applyStreamTransport(stream, tr)
	}
	if tls, ok := o["tls"].(map[string]any); ok && tls["enabled"] == true {
		applyStreamTLS(stream, tls)
	}
	return stream
}

func applyStreamTransport(stream, tr map[string]any) {
	kind, _ := tr["type"].(string)
	switch kind {
	case "xhttp":
		stream["network"] = "xhttp"
		xh := map[string]any{}
		for _, k := range []string{"path", "host", "mode", "headers"} {
			if v, ok := tr[k]; ok {
				xh[k] = v
			}
		}
		if v, ok := tr["no_grpc_header"].(bool); ok && v {
			xh["noGRPCHeader"] = true
		}
		if v, ok := tr["sc_max_each_post_bytes"].(string); ok && v != "" {
			xh["scMaxEachPostBytes"] = v
		}
		if v, ok := tr["sc_min_posts_interval_ms"].(string); ok && v != "" {
			xh["scMinPostsIntervalMs"] = v
		}
		stream["xhttpSettings"] = xh
	case "ws":
		stream["network"] = "ws"
		stream["wsSettings"] = map[string]any{"path": tr["path"], "headers": tr["headers"]}
	case "grpc":
		stream["network"] = "grpc"
		stream["grpcSettings"] = map[string]any{"serviceName": tr["service_name"]}
	case "httpupgrade":
		stream["network"] = "httpupgrade"
		stream["httpupgradeSettings"] = map[string]any{"path": tr["path"], "host": tr["host"]}
	}
}

func applyStreamTLS(stream, tls map[string]any) {
	fp := "chrome"
	if utls, ok := tls["utls"].(map[string]any); ok {
		if v, ok := utls["fingerprint"].(string); ok && v != "" {
			fp = v
		}
	}
	if reality, ok := tls["reality"].(map[string]any); ok && reality["enabled"] == true {
		stream["security"] = "reality"
		rs := map[string]any{
			"serverName":  tls["server_name"],
			"fingerprint": fp,
			"publicKey":   reality["public_key"],
		}
		if sid, ok := reality["short_id"].(string); ok {
			rs["shortId"] = sid
		}
		stream["realitySettings"] = rs
		return
	}
	stream["security"] = "tls"
	ts := map[string]any{"fingerprint": fp}
	if sni, ok := tls["server_name"].(string); ok && sni != "" {
		ts["serverName"] = sni
	}
	if ins, ok := tls["insecure"].(bool); ok && ins {
		ts["allowInsecure"] = true
	}
	if alpn, ok := tls["alpn"]; ok {
		ts["alpn"] = alpn
	}
	stream["tlsSettings"] = ts
}
