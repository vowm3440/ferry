package convert

import (
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ferry/internal/spec/policy"
)

const hysteriaOptionFields = "hop_interval hop_interval_max bbr_profile disable_chrome_parrot disable_path_mtu_discovery"

var hysteriaOptionKeys = strings.Fields(hysteriaOptionFields + " " + strings.ReplaceAll(hysteriaOptionFields, "_", "-"))

func parseHysteriaURL(line string) (draft, string) {
	u, ports, ok := hysteriaAuthority(line)
	if !ok {
		return draft{}, "Hysteria2 链接地址或端口无效"
	}
	q, err := url.ParseQuery(hysteriaQuery(u.RawQuery))
	if err != nil {
		return draft{}, "链接查询参数无效"
	}
	scheme, _, _ := strings.Cut(line, "://")
	omhy := strings.EqualFold(scheme, "omhy") || omhyQuery(q)
	if reason := validateHysteriaQuery(q, omhy); reason != "" {
		return draft{}, reason
	}
	password := u.User.Username()
	if suffix, present := u.User.Password(); present {
		password += ":" + suffix
	}
	if password == "" || !utf8.ValidString(password) {
		return draft{}, "Hysteria2 密码无效"
	}
	tls := tlsOptions(q)
	if q.Has("insecure") || q.Has("allowInsecure") {
		tls["insecure"] = truthy(q.Get("insecure")) || truthy(q.Get("allowInsecure"))
	}
	if q.Has("ech") && !omhy {
		if strings.HasPrefix(q.Get("ech"), "-----") {
			return draft{}, "ECH 参数应为 Base64"
		}
		tls["ech"] = map[string]any{"enabled": true, "config": q.Get("ech")}
	}
	o := map[string]any{"type": "hysteria2", "server": u.Hostname(), "password": password, "tls": tls}
	if omhy {
		o["type"] = "oh-my-hysteria"
		if reason := applyOMHYQuery(o, tls, q, scheme); reason != "" {
			return draft{}, reason
		}
	}
	if !applyHysteriaPorts(o, ports, q) {
		return draft{}, "Hysteria2 端口跳跃参数无效或冲突"
	}
	if o["server_ports"] != nil && omhyFixedPortObfs(q.Get("obfs")) {
		return draft{}, "此混淆不支持端口跳跃，请使用固定端口并移除 mport"
	}
	return draft{name: u.Fragment, outbound: o}, applyHysteriaQuery(o, q)
}

func applyHysteriaQuery(o map[string]any, q url.Values) string {
	raw := make(map[string]any, len(q))
	for k := range q {
		raw[k] = q.Get(k)
	}
	for _, k := range []string{"disable_chrome_parrot", "disable-chrome-parrot", "disable_path_mtu_discovery", "disable-path-mtu-discovery"} {
		if !q.Has(k) {
			continue
		}
		switch strings.ToLower(q.Get(k)) {
		case "0", "1", "false", "true":
			raw[k] = truthy(q.Get(k))
		default:
			return "Hysteria2 布尔参数无效"
		}
	}
	for _, k := range []string{"gecko-min-packet-size", "gecko-max-packet-size"} {
		if !q.Has(k) {
			continue
		}
		n, err := strconv.ParseUint(q.Get(k), 10, 16)
		if err != nil {
			return "Gecko 包大小无效"
		}
		raw[k] = int(n)
	}
	return applyHysteriaOptions(o, raw)
}

// net/url rejects port ranges. Isolate only the authority's port suffix,
// leaving the userinfo, escapes, path, query and fragment to net/url.
func hysteriaAuthority(line string) (*url.URL, string, bool) {
	_, rest, _ := strings.Cut(line, "://")
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	user, addr, found := strings.Cut(rest[:end], "@")
	if !found || strings.Contains(addr, "@") || strings.ContainsAny(addr, " \t\r\n%") {
		return nil, "", false
	}
	host, ports, hasPort := strings.Cut(addr, ":")
	if strings.HasPrefix(addr, "[") {
		ip, tail, closed := strings.Cut(addr[1:], "]")
		a, err := netip.ParseAddr(ip)
		if !closed || err != nil || !a.Is6() || (tail != "" && tail[0] != ':') {
			return nil, "", false
		}
		host = "[" + ip + "]"
		ports, hasPort = strings.CutPrefix(tail, ":")
	}
	if hasPort && (ports == "" || strings.Contains(ports, ":")) {
		return nil, "", false
	}
	u, err := url.Parse("hysteria2://" + user + "@" + host + rest[end:])
	if err != nil || !policy.Host(u.Hostname()) || (u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return nil, "", false
	}
	return u, ports, true
}

func applyHysteriaPorts(o map[string]any, authority string, q url.Values) bool {
	var ranges []string
	if strings.ContainsAny(authority, ",-") {
		var ok bool
		ranges, ok = policy.ParseHysteriaPorts(authority)
		if !ok {
			return false
		}
	} else if authority != "" {
		port, err := strconv.ParseUint(authority, 10, 16)
		if err != nil || port == 0 {
			return false
		}
		// The bridge takes one server address. Native Hysteria2 retains both fields.
		if o["type"] != "oh-my-hysteria" || !q.Has("mport") {
			o["server_port"] = int(port)
		}
	} else if !q.Has("mport") {
		o["server_port"] = 443
	}
	if q.Has("mport") {
		ports, ok := policy.ParseHysteriaPorts(q.Get("mport"))
		if !ok || (ranges != nil && !slices.Equal(ports, ranges)) {
			return false
		}
		ranges = ports
	}
	if ranges != nil {
		o["server_ports"] = ranges
	}
	return true
}

// Preserve literal '+' in inline Base64 and hystart++ before form decoding.
func hysteriaQuery(raw string) string {
	if !strings.Contains(raw, "+") {
		return raw
	}
	pairs := strings.Split(raw, "&")
	for i, pair := range pairs {
		key, value, _ := strings.Cut(pair, "=")
		if name, _ := url.QueryUnescape(key); name == "ech" || name == "mldsa-ca" || name == "slow-start" {
			pairs[i] = key + "=" + strings.ReplaceAll(value, "+", "%2B")
		}
	}
	return strings.Join(pairs, "&")
}

func validateHysteriaQuery(q url.Values, omhy bool) string {
	if _, reason := uniqueQuery(q, omhy); reason != "" {
		return reason
	}
	known := strings.Fields("security sni peer alpn insecure allowInsecure ech mport obfs obfs-password gecko-min-packet-size gecko-max-packet-size up upmbps down downmbps")
	known = append(known, hysteriaOptionKeys...)
	if omhy {
		known = append(known, omhyParams...)
	}
	for key := range q {
		if q.Get(key) == "" || !utf8.ValidString(q.Get(key)) {
			return "Hysteria2 参数为空或无效"
		}
	}
	if reason := unsupportedParam(q, known...); reason != "" {
		return reason
	}
	if q.Has("security") && q.Get("security") != "tls" {
		return "此协议必须使用 TLS"
	}
	return validateTLSParams(q, true)
}

func applyHysteriaOptions(o, raw map[string]any) string {
	for _, key := range []string{"up", "down", "upmbps", "downmbps"} {
		if v, exists := raw[key]; exists {
			n, ok := parseBandwidthMbps(v)
			field := strings.TrimSuffix(key, "mbps") + "_mbps"
			if !ok || (o[field] != nil && o[field] != n) {
				return "Hysteria2 带宽参数无效或冲突"
			}
			o[field] = n
		}
	}
	for field := range strings.FieldsSeq(hysteriaOptionFields) {
		for _, key := range []string{field, strings.ReplaceAll(field, "_", "-")} {
			v, exists := raw[key]
			if !exists {
				continue
			}
			if strings.HasPrefix(field, "hop_") {
				duration, ok := normalizeHopInterval(v)
				if !ok {
					return "Hysteria2 端口跳跃间隔无效"
				}
				v = duration
			}
			if prev, exists := o[field]; exists && !sameHysteriaOption(field, prev, v) {
				return "Hysteria2 参数冲突"
			}
			o[field] = v
		}
	}
	return applyHysteriaObfs(o, raw)
}

func sameHysteriaOption(field string, a, b any) bool {
	if strings.HasPrefix(field, "hop_") {
		da, errA := time.ParseDuration(a.(string))
		db, errB := time.ParseDuration(b.(string))
		return errA == nil && errB == nil && da == db
	}
	switch a.(type) {
	case string, bool:
		return a == b
	}
	return false
}

func applyHysteriaObfs(o, raw map[string]any) string {
	if o["type"] == "oh-my-hysteria" {
		return "" // applyOMHYQuery already parsed the selected obfuscation mode.
	}
	kindRaw, exists := raw["obfs"]
	kind, isStr := kindRaw.(string)
	if !exists || (isStr && isNoObfs(kind)) {
		if pw, ok := raw["obfs-password"]; ok {
			if s, ok := pw.(string); !exists || !ok || s != "" {
				return "未指定混淆类型"
			}
		}
		for _, key := range []string{"gecko-min-packet-size", "gecko-max-packet-size"} {
			if _, ok := raw[key]; ok {
				return "未指定混淆类型"
			}
		}
		return ""
	}
	if !isStr || (kind != "salamander" && kind != "gecko") {
		return "暂不支持此混淆类型"
	}
	obfs := map[string]any{"type": kind, "password": raw["obfs-password"]}
	for key, field := range map[string]string{"gecko-min-packet-size": "min_packet_size", "gecko-max-packet-size": "max_packet_size"} {
		if v, ok := raw[key]; ok {
			if kind != "gecko" {
				return "Gecko 包大小参数与混淆类型不匹配"
			}
			obfs[field] = v
		}
	}
	o["obfs"] = obfs
	return ""
}
