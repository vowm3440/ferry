package convert

import "errors"

func exportClash(o map[string]any) (map[string]any, error) {
	kind := scalar(o["type"])
	if kind == "shadowsocks" {
		kind = "ss"
	}
	if kind == "socks" {
		if version, ok := o["version"]; ok && version != "5" {
			return nil, errors.New("SOCKS4 节点无法无损导出为 Clash，请使用 sing-box JSON")
		}
		kind = "socks5"
	}
	r := map[string]any{"type": kind, "server": o["server"]}
	if port, ok := o["server_port"]; ok {
		r["port"] = port
	}
	for _, key := range []string{"uuid", "username", "password", "psk", "userkey", "reuse"} {
		if value, ok := o[key]; ok {
			r[key] = value
		}
	}
	if err := exportClashProtocolExtras(kind, r, o); err != nil {
		return nil, err
	}
	for key, field := range map[string]string{"flow": "flow", "method": "cipher", "security": "cipher", "alter_id": "alterId", "up_mbps": "up", "down_mbps": "down", "congestion_control": "congestion-controller", "udp_relay_mode": "udp-relay-mode"} {
		if value, ok := o[key]; ok {
			r[field] = value
		}
	}
	if value, ok := o["network"]; ok {
		if value != "tcp" {
			return nil, errors.New("仅 UDP 的节点请使用 sing-box JSON 导出")
		}
		r["udp"] = false
	}
	if o["zero_rtt_handshake"] != nil {
		return nil, errors.New("此节点参数尚不支持 Clash 导出，请使用 sing-box JSON")
	}
	if err := exportClashTLS(r, o); err != nil {
		return nil, err
	}
	if err := exportClashTransport(r, o); err != nil {
		return nil, err
	}
	return r, nil
}

func exportClashProtocolExtras(kind string, r, o map[string]any) error {
	switch kind {
	case "oh-my-hysteria":
		return errors.New("Clash 不支持 oh-my-hysteria，请使用 JSON 导出")
	case "hysteria2":
		return exportHysteriaClash(r, o)
	case "wireguard":
		return exportWireGuardClash(r, o)
	}
	if (kind == "shadowtls" || kind == "snell") && o["version"] != nil {
		r["version"] = o["version"]
	}
	if kind == "snell" && (o["obfs_mode"] != nil || o["obfs_host"] != nil) {
		obfs := map[string]any{}
		if v, ok := o["obfs_mode"]; ok {
			obfs["mode"] = v
		}
		if v, ok := o["obfs_host"]; ok {
			obfs["host"] = v
		}
		r["obfs-opts"] = obfs
	}
	return nil
}

func exportClashTLS(r, o map[string]any) error {
	if tls, ok := o["tls"].(map[string]any); ok {
		if !onlyKeys(tls, "enabled server_name insecure alpn disable_sni fragment utls reality ech") {
			return errors.New("TLS options cannot be represented completely as Clash YAML")
		}
		r["tls"] = tls["enabled"]
		for key, field := range map[string]string{"server_name": "servername", "insecure": "skip-cert-verify"} {
			if value, ok := tls[key]; ok {
				r[field] = value
			}
		}
		if o["type"] != "hysteria2" && (tls["alpn"] != nil || tls["disable_sni"] != nil) {
			return errors.New("此 TLS 参数尚不支持 Clash 导出，请使用 sing-box JSON")
		}
		if o["type"] != "hysteria2" && (tls["fragment"] != nil || tls["ech"] != nil) {
			return errors.New("TLS fragment or ECH cannot be represented completely as Clash YAML")
		}
		if utls, ok := tls["utls"].(map[string]any); ok {
			if !onlyKeys(utls, "enabled fingerprint") || utls["enabled"] != true {
				return errors.New("uTLS options cannot be represented completely as Clash YAML")
			}
			r["client-fingerprint"] = utls["fingerprint"]
		}
		if reality, ok := tls["reality"].(map[string]any); ok {
			if !onlyKeys(reality, "enabled public_key short_id") || reality["enabled"] != true {
				return errors.New("Reality options cannot be represented completely as Clash YAML")
			}
			value := map[string]any{"public-key": reality["public_key"]}
			if short, ok := reality["short_id"]; ok {
				value["short-id"] = short
			}
			r["reality-opts"] = value
		}
	}
	return nil
}

func exportClashTransport(r, o map[string]any) error {
	if transport, ok := o["transport"].(map[string]any); ok {
		r["network"] = transport["type"]
		switch transport["type"] {
		case "ws":
			opts := map[string]any{}
			for _, key := range []string{"path", "headers"} {
				if value, ok := transport[key]; ok {
					opts[key] = value
				}
			}
			r["ws-opts"] = opts
		case "grpc":
			r["grpc-opts"] = map[string]any{"grpc-service-name": transport["service_name"]}
		case "xhttp":
			opts := map[string]any{}
			for _, key := range []string{"path", "host", "mode", "headers"} {
				if value, ok := transport[key]; ok {
					opts[key] = value
				}
			}
			r["xhttp-opts"] = opts
		default:
			return errors.New("此传输方式尚不支持 Clash 导出")
		}
	}
	return nil
}
