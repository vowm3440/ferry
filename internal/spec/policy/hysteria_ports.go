package policy

import (
	"strconv"
	"strings"
)

const (
	maxHysteriaRanges = 32
	// sing-quic expands every range into a []uint16. Bound that list to 64 KiB.
	maxHysteriaPorts = 32768
)

type portRange struct{ first, last int }

func parsePortRange(s string) (portRange, bool) {
	a, b, ok := strings.Cut(s, ":")
	if !ok || len(s) > 32 {
		return portRange{}, false
	}
	lo, err1 := strconv.ParseUint(a, 10, 16)
	hi, err2 := strconv.ParseUint(b, 10, 16)
	return portRange{int(lo), int(hi)}, err1 == nil && err2 == nil && lo > 0 && lo <= hi
}

// ParseHysteriaPorts converts comma-separated ports and inclusive ranges to
// sing-box start:end strings, preserving the server's original order.
func ParseHysteriaPorts(raw string) ([]string, bool) {
	if len(raw) > maxHysteriaRanges*33 {
		return nil, false
	}
	var ports []string
	for token := range strings.SplitSeq(raw, ",") {
		token = strings.TrimSpace(token)
		if !strings.ContainsAny(token, "-:") {
			token += ":" + token
		}
		a, b, _ := strings.Cut(strings.Replace(token, "-", ":", 1), ":")
		r, ok := parsePortRange(strings.TrimSpace(a) + ":" + strings.TrimSpace(b))
		if !ok || len(ports) >= maxHysteriaRanges {
			return nil, false
		}
		ports = append(ports, strconv.Itoa(r.first)+":"+strconv.Itoa(r.last))
	}
	if !validPortRanges(ports) {
		return nil, false
	}
	return ports, true
}

func validServerPorts(value any) bool {
	list, ok := value.([]any)
	if !ok || len(list) > maxHysteriaRanges {
		return false
	}
	ports := make([]string, len(list))
	for i, item := range list {
		ports[i], _ = item.(string)
	}
	return validPortRanges(ports)
}

func validPortRanges(ports []string) bool {
	if len(ports) == 0 || len(ports) > maxHysteriaRanges {
		return false
	}
	var seen []portRange
	total := 0
	for _, s := range ports {
		r, ok := parsePortRange(s)
		if !ok {
			return false
		}
		total += r.last - r.first + 1
		if total > maxHysteriaPorts {
			return false
		}
		for _, prev := range seen {
			if r.first <= prev.last && prev.first <= r.last {
				return false
			}
		}
		seen = append(seen, r)
	}
	return true
}
