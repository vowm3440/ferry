package convert

import (
	"encoding/base64"
	"errors"
	"net/url"
	"slices"
	"strings"

	"ferry/internal/spec/policy"
)

// Keep the two sharing formats in sync. server_port is independent of the
// hopping list, so a ports-only node must never acquire a primary port.
func hysteriaShareFields(o map[string]any) map[string]any {
	fields := map[string]any{}
	if ranges, ok := o["server_ports"].([]any); ok {
		parts := make([]string, len(ranges))
		for i, r := range ranges {
			start, end, _ := strings.Cut(scalar(r), ":")
			parts[i] = start
			if start != end {
				parts[i] += "-" + end
			}
		}
		fields["ports"] = strings.Join(parts, ",")
	}
	for k := range strings.FieldsSeq(hysteriaOptionFields) {
		if v, ok := o[k]; ok {
			fields[strings.ReplaceAll(k, "_", "-")] = v
		}
	}
	if obfs, ok := o["obfs"].(map[string]any); ok {
		fields["obfs"], fields["obfs-password"] = obfs["type"], obfs["password"]
		for _, key := range []string{"min_packet_size", "max_packet_size"} {
			if v, ok := obfs[key]; ok {
				fields["gecko-"+strings.ReplaceAll(key, "_", "-")] = v
			}
		}
	}
	return fields
}

func onlyKeys(o map[string]any, keys string) bool {
	allowed := strings.Fields(keys)
	for k := range o {
		if !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}

func exportHysteriaURI(q url.Values, o map[string]any, detour string) error {
	unsupported := errors.New("Hysteria2 参数无法完整表示为 URI，请使用 sing-box JSON")
	tls, _ := o["tls"].(map[string]any)
	if detour != "" || !onlyKeys(o, "type server server_port server_ports password tls obfs up_mbps down_mbps "+hysteriaOptionFields) ||
		!onlyKeys(tls, "enabled server_name insecure alpn ech") || o["bbr_profile"] == "" {
		return unsupported
	}
	if alpn, ok := tls["alpn"].([]any); ok {
		if len(alpn) == 0 {
			return unsupported
		}
		for _, v := range alpn {
			if strings.Contains(scalar(v), ",") {
				return unsupported
			}
		}
	}
	if ech, ok := tls["ech"].(map[string]any); ok {
		config, err := exportECHConfig(ech["config"])
		if err != nil || ech["enabled"] != true {
			return unsupported
		}
		q.Set("ech", config)
	}
	for k, v := range hysteriaShareFields(o) {
		switch k {
		case "ports":
			k = "mport"
		case "hop-interval", "hop-interval-max", "bbr-profile", "disable-chrome-parrot", "disable-path-mtu-discovery":
			k = strings.ReplaceAll(k, "-", "_")
		}
		q.Set(k, scalar(v))
	}
	return nil
}

func exportECHConfig(value any) (string, error) {
	data, ok := policy.DecodeECHConfig(value)
	if !ok {
		return "", errors.New("无法导出无效的 ECH 配置")
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

func exportHysteriaClash(r, o map[string]any) error {
	for k, v := range hysteriaShareFields(o) {
		r[k] = v
	}
	for k, field := range map[string]string{"tcp_fast_open": "tfo", "tcp_multi_path": "mptcp"} {
		if v, ok := o[k]; ok {
			r[field] = v
		}
	}
	if strategy, ok := o["domain_strategy"].(string); ok {
		r["ip-version"] = map[string]string{"": "dual", "ipv4_only": "ipv4", "ipv6_only": "ipv6", "prefer_ipv4": "ipv4-prefer", "prefer_ipv6": "ipv6-prefer"}[strategy]
	}
	tls, _ := o["tls"].(map[string]any)
	if !onlyKeys(tls, "enabled server_name insecure alpn ech disable_sni fragment utls reality") {
		return errors.New("Hysteria2 TLS 参数无法完整表示为 Clash，请使用 sing-box JSON")
	}
	for k, field := range map[string]string{"alpn": "alpn", "disable_sni": "disable-sni", "fragment": "tls-fragment"} {
		if v, ok := tls[k]; ok {
			r[field] = v
		}
	}
	if ech, ok := tls["ech"].(map[string]any); ok {
		opts := map[string]any{"enable": ech["enabled"]}
		if cfg, exists := ech["config"]; exists {
			text, err := exportECHConfig(cfg)
			if err != nil {
				return err
			}
			opts["config"] = text
		}
		r["ech-opts"] = opts
	}
	return nil
}
