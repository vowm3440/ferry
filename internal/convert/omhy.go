package convert

import (
	"net/url"
	"strconv"
	"strings"
)

// Upstream's shareURIRequirement uses strconv.ParseBool. F is a no-op that
// cannot weaken local policy and leaves explicit 0 and false distinguishable.
const omhyMarker = "F"

// These parameters select the bridge even when an option is explicitly false.
// Protocol-specific ranges and combinations are checked by the outbound policy.
var omhyParams = strings.Fields("pinSHA256 require-pqc pqc-group mldsa-ca require-mldsa blink-fragmentation blink-max-packet-size blink-padding-max blink-junk-packets carakan-target-entropy netfront-extra-ports netfrontlite-extra-ports congestion slow-start fast-open fast_open fastopen disable-loss-compensation")

func isNoObfs(kind string) bool {
	return kind == "" || strings.EqualFold(kind, "none") || strings.EqualFold(kind, "plain")
}

// Only the obfuscators shared with native Hysteria2 support port hopping.
func omhyFixedPortObfs(kind string) bool {
	return !isNoObfs(kind) && kind != "gecko" && kind != "salamander"
}

func omhyQuery(q url.Values) bool {
	if omhyFixedPortObfs(q.Get("obfs")) {
		return true
	}
	for _, key := range omhyParams {
		if q.Has(key) {
			return true
		}
	}
	return false
}

func applyOMHYQuery(o, tls map[string]any, q url.Values, scheme string) string {
	for key, field := range map[string]string{"pinSHA256": "pin_sha256", "mldsa-ca": "mldsa_ca", "ech": "ech"} {
		if q.Has(key) {
			tls[field] = q.Get(key)
		}
	}
	for _, key := range []string{"pqc-group", "congestion", "slow-start"} {
		if q.Has(key) {
			o[strings.ReplaceAll(key, "-", "_")] = q.Get(key)
		}
	}
	// Only exported hysteria2 links without another discriminator need a marker.
	if scheme == "hysteria2" && q.Get("require-pqc") == omhyMarker {
		q.Del("require-pqc")
		if omhyQuery(q) {
			q.Set("require-pqc", omhyMarker)
		}
	}
	if reason := applyOMHYBools(o, tls, q); reason != "" {
		return reason
	}
	return applyOMHYObfs(o, q)
}

func applyOMHYBools(o, tls map[string]any, q url.Values) string {
	for _, item := range []struct {
		key, field string
		inTLS      bool
	}{
		{"require-pqc", "require_pqc", false},
		{"require-mldsa", "require_mldsa", true},
		{"fast-open", "fast_open", false},
		{"fast_open", "fast_open", false},
		{"fastopen", "fast_open", false},
		{"disable-loss-compensation", "disable_loss_compensation", false},
	} {
		if !q.Has(item.key) {
			continue
		}
		value, err := strconv.ParseBool(q.Get(item.key))
		if err != nil {
			return "oh-my-hysteria 布尔参数无效"
		}
		target := o
		if item.inTLS {
			target = tls
		}
		if prev, exists := target[item.field]; exists && prev != value {
			return "oh-my-hysteria 参数冲突"
		}
		target[item.field] = value
	}
	return ""
}

func applyOMHYObfs(o map[string]any, q url.Values) string {
	kind := q.Get("obfs")
	if isNoObfs(kind) {
		kind = ""
	}
	if kind == "" && q.Has("obfs-password") {
		return "未指定混淆类型"
	}
	if kind != "" && !q.Has("obfs-password") {
		return "缺少混淆密码"
	}
	obfs := map[string]any{"type": kind, "password": q.Get("obfs-password")}
	for _, key := range []string{"gecko-min-packet-size", "gecko-max-packet-size", "blink-max-packet-size", "blink-fragmentation", "blink-padding-max", "blink-junk-packets", "carakan-target-entropy", "netfront-extra-ports", "netfrontlite-extra-ports"} {
		if !q.Has(key) {
			continue
		}
		prefix, suffix, _ := strings.Cut(key, "-")
		if kind != prefix {
			return "oh-my-hysteria 混淆参数与类型不匹配"
		}
		value, ok := omhyObfsValue(suffix, q.Get(key))
		if !ok {
			return "oh-my-hysteria 混淆参数无效"
		}
		obfs[strings.ReplaceAll(suffix, "-", "_")] = value
	}
	if kind != "" {
		o["obfs"] = obfs
	}
	return ""
}

func omhyObfsValue(key, raw string) (any, bool) {
	switch key {
	case "fragmentation":
		return raw == "1", raw == "1" || raw == "0"
	case "target-entropy":
		n, err := strconv.ParseFloat(raw, 64)
		return n, err == nil
	case "extra-ports":
		parts := strings.SplitN(raw, ",", 4)
		ports := make([]int, len(parts))
		for i, part := range parts {
			n, err := strconv.ParseUint(part, 10, 16)
			if err != nil {
				return nil, false
			}
			ports[i] = int(n)
		}
		return ports, true
	default:
		n, err := strconv.ParseUint(raw, 10, 16)
		return n, err == nil
	}
}
