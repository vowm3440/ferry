package policy

func validXHTTPTransport(o map[string]any) bool {
	if !allowed(o, "type host path mode no_grpc_header sc_max_each_post_bytes sc_min_posts_interval_ms headers") {
		return false
	}
	if !optionalStrings(o, "host path mode sc_max_each_post_bytes sc_min_posts_interval_ms", 2048) {
		return false
	}
	if host, exists := o["host"]; exists && host != "" && !Host(host.(string)) {
		return false
	}
	if !validTransportPath(o["path"]) {
		return false
	}
	if !optionalChoice(o, "mode", "", "auto", "packet-up", "stream-up", "stream-one") {
		return false
	}
	if v, exists := o["no_grpc_header"]; exists {
		if _, ok := v.(bool); !ok {
			return false
		}
	}
	if value, exists := o["headers"]; exists {
		return validHeaders(value)
	}
	return true
}
