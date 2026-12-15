package convert

import (
	"net/url"
	"strconv"
	"strings"
)

func parseModernURL(line, kind string) (draft, string) {
	u, q, reason := parseURL(line, "443")
	if reason != "" {
		return draft{}, reason
	}
	if security := q.Get("security"); security != "" && security != "tls" {
		return draft{}, "此协议必须使用 TLS"
	}
	if reason = validateTLSParams(q, true); reason != "" {
		return draft{}, reason
	}
	o := base(kind, u)
	password := u.User.Username()
	if kind == "tuic" {
		o["uuid"] = password
		password, _ = u.User.Password()
	} else if suffix, present := u.User.Password(); present {
		password += ":" + suffix
	}
	if password == "" {
		return draft{}, "缺少密码"
	}
	o["password"], o["tls"] = password, tlsOptions(q)
	known := []string{"security", "sni", "peer", "alpn", "insecure", "allowInsecure"}
	switch kind {
	case "tuic":
		known = append(known, "congestion_control", "udp_relay_mode", "zero_rtt_handshake", "disable_sni", "heartbeat")
		reason = applyTUIC(o, q)
	case "anytls":
		known = append(known, "fp")
	}
	if reason != "" {
		return draft{}, reason
	}
	return draft{name: u.Fragment, outbound: o}, unsupportedParam(q, known...)
}

func parseBandwidthMbps(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		return v, v >= 0 && v <= 1000000
	case int64:
		return int(v), v >= 0 && v <= 1000000
	case float64:
		n := int(v)
		return n, float64(n) == v && n >= 0 && n <= 1000000
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		lower := strings.ToLower(s)
		mult := 1
		switch {
		case strings.HasSuffix(lower, "gbps"):
			mult = 1000
			s = strings.TrimSpace(s[:len(s)-4])
		case strings.HasSuffix(lower, "mbps"):
			s = strings.TrimSpace(s[:len(s)-4])
		case strings.HasSuffix(lower, "g"):
			mult = 1000
			s = strings.TrimSpace(s[:len(s)-1])
		case strings.HasSuffix(lower, "m"):
			s = strings.TrimSpace(s[:len(s)-1])
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > 1000000/mult {
			return 0, false
		}
		return n * mult, true
	default:
		return 0, false
	}
}

func normalizeHopInterval(raw any) (string, bool) {
	switch v := raw.(type) {
	case int:
		return strconv.Itoa(v) + "s", v >= 5 && v <= 86400
	case int64:
		return strconv.FormatInt(v, 10) + "s", v >= 5 && v <= 86400
	case float64:
		n := int(v)
		return strconv.Itoa(n) + "s", float64(n) == v && n >= 5 && n <= 86400
	case string:
		s := strings.TrimSpace(v)
		if n, err := strconv.Atoi(s); err == nil {
			return strconv.Itoa(n) + "s", n >= 5 && n <= 86400
		}
		return s, s != "" && len(s) <= 32
	default:
		return "", false
	}
}

func applyTUIC(o map[string]any, q url.Values) string {
	for _, key := range []string{"congestion_control", "udp_relay_mode", "heartbeat"} {
		if value := q.Get(key); value != "" {
			o[key] = value
		}
	}
	for _, key := range []string{"zero_rtt_handshake", "disable_sni"} {
		value := q.Get(key)
		if value == "" {
			continue
		}
		switch strings.ToLower(value) {
		case "0", "1", "true", "false":
		default:
			return "TUIC 布尔参数无效"
		}
		if key == "disable_sni" {
			o["tls"].(map[string]any)[key] = truthy(value)
		} else {
			o[key] = truthy(value)
		}
	}
	return ""
}
