package policy

import "time"

func validDuration(value any, minD, maxD time.Duration) bool {
	text, ok := value.(string)
	if !ok || text == "" || len(text) > 32 {
		return false
	}
	d, err := time.ParseDuration(text)
	return err == nil && d >= minD && d <= maxD
}

func validMultiplex(value any) bool {
	o, ok := value.(map[string]any)
	if !ok || !allowed(o, "enabled protocol max_connections min_streams max_streams padding brutal") {
		return false
	}
	for _, key := range []string{"enabled", "padding"} {
		if v, exists := o[key]; exists {
			if _, ok := v.(bool); !ok {
				return false
			}
		}
	}
	if !optionalChoice(o, "protocol", "smux", "yamux", "h2mux") {
		return false
	}
	if !optionalInteger(o, "max_connections", 0, 64) || !optionalInteger(o, "min_streams", 0, 64) || !optionalInteger(o, "max_streams", 0, 256) {
		return false
	}
	if brutal, exists := o["brutal"]; exists {
		return validBrutal(brutal)
	}
	return true
}

func validBrutal(value any) bool {
	o, ok := value.(map[string]any)
	if !ok || !allowed(o, "enabled up_mbps down_mbps") {
		return false
	}
	if v, exists := o["enabled"]; exists {
		if _, ok := v.(bool); !ok {
			return false
		}
	}
	return optionalInteger(o, "up_mbps", 0, 1000000) && optionalInteger(o, "down_mbps", 0, 1000000)
}

func validUoT(value any) bool {
	if _, ok := value.(bool); ok {
		return true
	}
	o, ok := value.(map[string]any)
	if !ok || !allowed(o, "enabled version") {
		return false
	}
	if v, exists := o["enabled"]; exists {
		if _, ok := v.(bool); !ok {
			return false
		}
	}
	return optionalInteger(o, "version", 1, 2)
}

func validECH(value any) bool {
	o, ok := value.(map[string]any)
	if !ok || !allowed(o, "enabled config") {
		return false
	}
	if _, ok := o["enabled"].(bool); !ok {
		return false
	}
	if cfg, exists := o["config"]; exists {
		block, ok := InlineECHConfig(cfg)
		if !ok {
			return false
		}
		o["config"] = []any{block}
	}
	return true
}
