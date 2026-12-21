package convert

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"

	"ferry/internal/spec"
)

func exportURI(node spec.ParsedNode) (string, error) {
	if node.Bridge == "omhy" {
		return exportOMHYURI(node)
	}
	if node.Detour != "" {
		return "", errors.New("URI cannot represent detour chains; export sing-box JSON or Clash YAML instead")
	}
	kind, o := node.Kind, node.Fields
	if kind == "http" || o["network"] != nil {
		return "", errors.New("此节点的参数无法完整表示为 URI，请使用 sing-box JSON")
	}
	host := scalar(o["server"])
	if port, ok := o["server_port"]; ok {
		host = net.JoinHostPort(host, scalar(port))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u := &url.URL{Scheme: kind, Host: host, Fragment: node.Tag}
	q := url.Values{}
	if err := exportTLS(q, o, kind); err != nil {
		return "", err
	}
	if err := exportTransport(q, o); err != nil {
		return "", err
	}
	if kind == "vmess" {
		return exportVMess(node.Tag, o, q)
	}
	if err := setURIUser(u, q, o, kind); err != nil {
		return "", err
	}
	for key, query := range map[string]string{"up_mbps": "upmbps", "down_mbps": "downmbps", "congestion_control": "congestion_control", "udp_relay_mode": "udp_relay_mode", "zero_rtt_handshake": "zero_rtt_handshake"} {
		if value, ok := o[key]; ok {
			q.Set(query, scalar(value))
		}
	}
	if kind == "hysteria2" {
		if err := exportHysteriaURI(q, o, node.Detour); err != nil {
			return "", err
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func setURIUser(u *url.URL, q url.Values, o map[string]any, kind string) error {
	switch kind {
	case "vless":
		return setURIVLESS(u, q, o)
	case "trojan", "hysteria2", "anytls":
		if kind == "anytls" && !onlyKeys(o, "type server server_port password tls") {
			return errors.New("AnyTLS options cannot be represented completely as a URI")
		}
		u.User = url.User(scalar(o["password"]))
	case "tuic":
		return setURITUIC(u, q, o)
	case "shadowsocks":
		return setURIShadowsocks(u, o)
	case "socks":
		return setURISocks(u, o)
	case "wireguard":
		return exportWireGuardURI(u, q, o)
	default:
		return errors.New("此协议尚不支持 URI 导出")
	}
	return nil
}

func setURIVLESS(u *url.URL, q url.Values, o map[string]any) error {
	if o["encryption"] != nil && o["encryption"] != "none" {
		return errors.New("URI cannot represent this VLESS encryption setting")
	}
	u.User = url.User(scalar(o["uuid"]))
	q.Set("encryption", "none")
	if o["flow"] != nil {
		q.Set("flow", scalar(o["flow"]))
	}
	if o["packet_encoding"] != nil {
		q.Set("packetEncoding", scalar(o["packet_encoding"]))
	}
	return nil
}

func setURITUIC(u *url.URL, q url.Values, o map[string]any) error {
	if !onlyKeys(o, "type server server_port uuid password tls congestion_control udp_relay_mode zero_rtt_handshake heartbeat") {
		return errors.New("TUIC options cannot be represented completely as a URI")
	}
	u.User = url.UserPassword(scalar(o["uuid"]), scalar(o["password"]))
	if o["heartbeat"] != nil {
		q.Set("heartbeat", scalar(o["heartbeat"]))
	}
	return nil
}

func setURIShadowsocks(u *url.URL, o map[string]any) error {
	if !onlyKeys(o, "type server server_port method password") {
		return errors.New("Shadowsocks options cannot be represented completely as a URI")
	}
	u.Scheme = "ss"
	u.User = url.User(base64.RawURLEncoding.EncodeToString([]byte(scalar(o["method"]) + ":" + scalar(o["password"]))))
	return nil
}

func setURISocks(u *url.URL, o map[string]any) error {
	u.Scheme = "socks5"
	if !onlyKeys(o, "type server server_port version username password") {
		return errors.New("SOCKS options cannot be represented completely as a URI")
	}
	if o["version"] != nil && o["version"] != "5" {
		return errors.New("URI 导出仅支持 SOCKS5")
	}
	if o["username"] != nil {
		u.User = url.UserPassword(scalar(o["username"]), scalar(o["password"]))
	}
	return nil
}

func exportTLS(q url.Values, o map[string]any, kind string) error {
	raw, exists := o["tls"]
	if !exists {
		return nil
	}
	tls, ok := raw.(map[string]any)
	if !ok {
		return errors.New("TLS options cannot be represented completely as a URI")
	}
	if tls["enabled"] != true {
		if !onlyKeys(tls, "enabled") {
			return errors.New("TLS options cannot be represented completely as a URI")
		}
		return nil
	}
	if !tlsKeysAllowedForURI(tls, kind) {
		return errors.New("TLS options cannot be represented completely as a URI")
	}
	q.Set("security", "tls")
	if tls["server_name"] != nil {
		q.Set("sni", scalar(tls["server_name"]))
	}
	if tls["insecure"] != nil {
		q.Set("insecure", scalar(tls["insecure"]))
	}
	if err := exportTLSALPN(q, tls); err != nil {
		return err
	}
	return exportTLSExtensions(q, tls, kind)
}

func tlsKeysAllowedForURI(tls map[string]any, kind string) bool {
	allowed := "enabled server_name insecure alpn utls reality"
	if kind == "tuic" {
		allowed += " disable_sni"
	}
	if kind == "hysteria2" {
		allowed += " ech"
	}
	return onlyKeys(tls, allowed)
}

func exportTLSALPN(q url.Values, tls map[string]any) error {
	alpn, ok := tls["alpn"].([]any)
	if !ok {
		return nil
	}
	items := make([]string, 0, len(alpn))
	for _, value := range alpn {
		text := scalar(value)
		if text == "" || strings.Contains(text, ",") {
			return errors.New("ALPN options cannot be represented completely as a URI")
		}
		items = append(items, text)
	}
	q.Set("alpn", strings.Join(items, ","))
	return nil
}

func exportTLSExtensions(q url.Values, tls map[string]any, kind string) error {
	if utls, ok := tls["utls"].(map[string]any); ok {
		if !onlyKeys(utls, "enabled fingerprint") || utls["enabled"] != true {
			return errors.New("uTLS options cannot be represented completely as a URI")
		}
		q.Set("fp", scalar(utls["fingerprint"]))
	}
	if reality, ok := tls["reality"].(map[string]any); ok {
		if !onlyKeys(reality, "enabled public_key short_id") || reality["enabled"] != true {
			return errors.New("Reality options cannot be represented completely as a URI")
		}
		q.Set("security", "reality")
		q.Set("pbk", scalar(reality["public_key"]))
		q.Set("sid", scalar(reality["short_id"]))
	}
	if tls["disable_sni"] != nil {
		if kind != "tuic" {
			return errors.New("此 TLS 参数无法表示为 URI，请使用 JSON 导出")
		}
		q.Set("disable_sni", scalar(tls["disable_sni"]))
	}
	return nil
}

func exportTransport(q url.Values, o map[string]any) error {
	t, ok := o["transport"].(map[string]any)
	if !ok {
		return nil
	}
	q.Set("type", scalar(t["type"]))
	switch t["type"] {
	case "grpc":
		if !onlyKeys(t, "type service_name") {
			return errors.New("gRPC transport options cannot be represented completely as a URI")
		}
		q.Set("serviceName", scalar(t["service_name"]))
	case "ws":
		if !onlyKeys(t, "type path headers max_early_data early_data_header_name") {
			return errors.New("WebSocket transport options cannot be represented completely as a URI")
		}
		q.Set("path", scalar(t["path"]))
		if earlyData, ok := t["max_early_data"]; ok {
			if t["early_data_header_name"] != "Sec-WebSocket-Protocol" {
				return errors.New("WebSocket early-data header cannot be represented completely as a URI")
			}
			q.Set("path", scalar(t["path"])+"?ed="+scalar(earlyData))
		} else if t["early_data_header_name"] != nil {
			return errors.New("WebSocket early-data header cannot be represented completely as a URI")
		}
		if headers, ok := t["headers"].(map[string]any); ok {
			for key, value := range headers {
				if !strings.EqualFold(key, "Host") {
					return errors.New("自定义 HTTP 请求头无法完整表示为 URI")
				}
				q.Set("host", scalar(value))
			}
		}
	default:
		return errors.New("此传输参数无法表示为 URI，请使用 JSON 导出")
	}
	return nil
}

func exportVMess(name string, o map[string]any, q url.Values) (string, error) {
	v := map[string]any{"v": "2", "ps": name, "add": o["server"], "port": scalar(o["server_port"]), "id": o["uuid"], "aid": "0", "scy": "auto", "net": "tcp", "type": "none", "host": q.Get("host"), "path": q.Get("path"), "tls": "", "sni": q.Get("sni"), "alpn": q.Get("alpn")}
	if o["alter_id"] != nil {
		v["aid"] = scalar(o["alter_id"])
	}
	if o["security"] != nil {
		v["scy"] = o["security"]
	}
	if q.Get("type") != "" {
		v["net"] = q.Get("type")
	}
	if q.Get("type") == "grpc" {
		v["path"] = q.Get("serviceName")
	}
	if q.Get("security") != "" {
		if q.Get("security") != "tls" {
			return "", errors.New("VMess URI 不支持此 TLS 选项")
		}
		v["tls"] = "tls"
	}
	for _, key := range []string{"insecure", "fp"} {
		if q.Get(key) != "" {
			v[key] = q.Get(key)
		}
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "", errors.New("VMess 无法编码")
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(data), nil
}
