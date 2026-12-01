package policy

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var durationPattern = regexp.MustCompile(`^[0-9]+(ms|s|m|h)$`)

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

func validServerPorts(value any) bool {
	list, ok := value.([]any)
	if !ok || len(list) == 0 || len(list) > 32 {
		return false
	}
	for _, item := range list {
		text, ok := item.(string)
		if !ok || len(text) > 32 {
			return false
		}
		startText, endText, hasColon := strings.Cut(text, ":")
		if !hasColon {
			return false
		}
		start, err1 := strconv.Atoi(startText)
		end, err2 := strconv.Atoi(endText)
		if err1 != nil || err2 != nil || start < 1 || end > 65535 || start > end {
			return false
		}
	}
	return true
}

func validECH(value any) bool {
	o, ok := value.(map[string]any)
	if !ok || !allowed(o, "enabled config pq_signature_schemes_enabled dynamic_record_sizing_disabled") {
		return false
	}
	for _, key := range []string{"enabled", "pq_signature_schemes_enabled", "dynamic_record_sizing_disabled"} {
		if v, exists := o[key]; exists {
			if _, ok := v.(bool); !ok {
				return false
			}
		}
	}
	if cfg, exists := o["config"]; exists {
		list, ok := cfg.([]any)
		if !ok || len(list) > 64 {
			return false
		}
		for _, item := range list {
			text, ok := item.(string)
			if !ok || len(text) > 4096 {
				return false
			}
		}
	}
	return true
}

var _ = durationPattern
