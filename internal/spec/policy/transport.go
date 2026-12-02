package policy

import (
	"strings"
	"time"
	"unicode"
)

func validTLS(value any) bool {
	o, ok := value.(map[string]any)
	if !ok || !allowed(o, "enabled engine server_name insecure alpn utls reality disable_sni fragment fragment_fallback_delay record_fragment ech") {
		return false
	}
	if o["enabled"] != true {
		return len(o) == 0 || (len(o) == 1 && o["enabled"] == false)
	}
	if !optionalChoice(o, "engine", "", "go", "windows") {
		return false
	}
	for _, key := range []string{"enabled", "insecure", "disable_sni", "fragment", "record_fragment"} {
		if value, exists := o[key]; exists {
			if _, ok := value.(bool); !ok {
				return false
			}
		}
	}
	if value, exists := o["fragment_fallback_delay"]; exists && !validDuration(value, time.Millisecond, time.Minute) {
		return false
	}
	if value, exists := o["server_name"]; exists {
		name, ok := value.(string)
		if !ok || !Host(name) {
			return false
		}
	}
	if value, exists := o["alpn"]; exists && !validStringList(value, 16, 255) {
		return false
	}
	if value, exists := o["utls"]; exists && !validUTLS(value) {
		return false
	}
	if value, exists := o["reality"]; exists && !validReality(value) {
		return false
	}
	if value, exists := o["ech"]; exists && !validECH(value) {
		return false
	}
	return true
}

func validStringList(value any, maxItems, maxLen int) bool {
	list, ok := value.([]any)
	if !ok || len(list) > maxItems {
		return false
	}
	for _, item := range list {
		text, ok := item.(string)
		if !ok || text == "" || len(text) > maxLen {
			return false
		}
	}
	return true
}

func validTransport(value any) bool {
	o, ok := value.(map[string]any)
	if !ok {
		return false
	}
	kind, _ := o["type"].(string)
	switch kind {
	case "grpc":
		return validGRPCTransport(o)
	case "ws":
		return validWSTransport(o)
	case "httpupgrade":
		return validHTTPUpgradeTransport(o)
	case "http":
		return validHTTPTransport(o)
	case "quic":
		return allowed(o, "type")
	case "xhttp":
		return validXHTTPTransport(o)
	default:
		return false
	}
}

func validGRPCTransport(o map[string]any) bool {
	if !allowed(o, "type service_name idle_timeout ping_timeout permit_without_stream") || !optionalStrings(o, "service_name", 2048) {
		return false
	}
	if v, exists := o["idle_timeout"]; exists && !validDuration(v, time.Second, time.Hour) {
		return false
	}
	if v, exists := o["ping_timeout"]; exists && !validDuration(v, time.Second, time.Hour) {
		return false
	}
	if v, exists := o["permit_without_stream"]; exists {
		if _, ok := v.(bool); !ok {
			return false
		}
	}
	return true
}

func validWSTransport(o map[string]any) bool {
	if !allowed(o, "type path headers max_early_data early_data_header_name") || !optionalStrings(o, "path early_data_header_name", 2048) {
		return false
	}
	if !validTransportPath(o["path"]) || !optionalInteger(o, "max_early_data", 0, 65535) {
		return false
	}
	if value, exists := o["headers"]; exists {
		return validHeaders(value)
	}
	return true
}

func validHTTPUpgradeTransport(o map[string]any) bool {
	if !allowed(o, "type host path headers") || !optionalStrings(o, "host path", 2048) {
		return false
	}
	if host, exists := o["host"]; exists && !Host(host.(string)) {
		return false
	}
	if !validTransportPath(o["path"]) {
		return false
	}
	if value, exists := o["headers"]; exists {
		return validHeaders(value)
	}
	return true
}

func validHTTPTransport(o map[string]any) bool {
	if !allowed(o, "type host path method headers") || !optionalStrings(o, "path method", 2048) {
		return false
	}
	if !validTransportPath(o["path"]) || !optionalChoice(o, "method", "", "GET", "POST", "PUT", "DELETE", "HEAD", "OPTIONS", "PATCH") {
		return false
	}
	if host, exists := o["host"]; exists && !validHostOrList(host) {
		return false
	}
	if value, exists := o["headers"]; exists {
		return validHeaders(value)
	}
	return true
}

func validHostOrList(value any) bool {
	if text, ok := value.(string); ok {
		return Host(text)
	}
	list, ok := value.([]any)
	if !ok || len(list) == 0 || len(list) > 16 {
		return false
	}
	for _, item := range list {
		text, ok := item.(string)
		if !ok || !Host(text) {
			return false
		}
	}
	return true
}

func validTransportPath(path any) bool {
	if path == nil {
		return true
	}
	text, ok := path.(string)
	return ok && strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "//") && !strings.Contains(text, `\`)
}

func validHeaders(value any) bool {
	o, ok := value.(map[string]any)
	if !ok || len(o) > 32 {
		return false
	}
	for key, val := range o {
		if len(key) == 0 || len(key) > 128 || strings.ContainsAny(key, " \r\n:\t") {
			return false
		}
		if !validHeaderValue(val) {
			return false
		}
	}
	return true
}

func validHeaderValue(value any) bool {
	if text, ok := value.(string); ok {
		return len(text) <= 2048 && !strings.ContainsFunc(text, unicode.IsControl)
	}
	list, ok := value.([]any)
	if !ok || len(list) == 0 || len(list) > 16 {
		return false
	}
	for _, item := range list {
		text, ok := item.(string)
		if !ok || len(text) > 2048 || strings.ContainsFunc(text, unicode.IsControl) {
			return false
		}
	}
	return true
}
