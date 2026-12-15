// Package safefetch binds each HTTP destination to a validated address.
package safefetch

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"ferry/internal/spec/policy"
	"golang.org/x/net/idna"
)

const MaxSubscriptionBytes = 10 << 20
const DefaultProbeURL = "https://www.gstatic.com/generate_204"
const ProbeReplacementWarning = "分组提供的探测地址已替换为默认公网测速地址"

// Normalize after deriving the group ID: persisted selection and routing rules
// continue referring to the same group on the next subscription update.
func NormalizeImportedProbe(target *string) bool {
	if *target == "" || *target == DefaultProbeURL || trustedConnectivityProbe(*target) {
		return false
	}
	*target = DefaultProbeURL
	return true
}

func trustedConnectivityProbe(raw string) bool {
	switch raw {
	case "http://www.gstatic.com/generate_204", "https://www.gstatic.com/generate_204",
		"http://connectivitycheck.gstatic.com/generate_204", "https://connectivitycheck.gstatic.com/generate_204",
		"http://cp.cloudflare.com/generate_204", "https://cp.cloudflare.com/generate_204",
		"http://www.apple.com/library/test/success.html", "https://www.apple.com/library/test/success.html":
		return true
	default:
		return false
	}
}

var (
	ErrUnavailable = errors.New("网络暂时不可用")
	ErrPolicy      = errors.New("目标地址或网络响应未通过安全校验")
	excluded       = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
		netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("3fff::/20"),
	}
	globalIPv6 = netip.MustParsePrefix("2000::/3")
	sharedIPv4 = netip.MustParsePrefix("100.64.0.0/10")
)

func PublicIP(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || (addr.Is6() && !globalIPv6.Contains(addr)) {
		return false
	}
	for _, prefix := range excluded {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func LocalHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || sharedIPv4.Contains(ip)
}

func PublicHost(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if ip, err := netip.ParseAddr(host); err == nil {
		return PublicIP(ip)
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil || !policy.Host(ascii) || LocalHost(ascii) {
		return false
	}
	if ip, err := netip.ParseAddr(ascii); err == nil {
		return PublicIP(ip)
	}
	return !legacyNumericHost(ascii)
}

// Some resolvers interpret abbreviated, octal or hexadecimal IPv4 spellings.
// Only a literal parsed by netip may designate a numerical destination.
func legacyNumericHost(host string) bool {
	for _, part := range strings.Split(strings.ToLower(host), ".") {
		if part != "" && strings.Trim(part, "0123456789") == "" {
			continue
		}
		if len(part) > 2 && strings.HasPrefix(part, "0x") && strings.Trim(part[2:], "0123456789abcdef") == "" {
			continue
		}
		return false
	}
	return true
}

func SubscriptionURL(raw string) (*url.URL, error) {
	text := strings.TrimSpace(raw)
	if text == "" || len(text) > 4096 {
		return nil, ErrPolicy
	}
	u, err := url.Parse(text)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		strings.ContainsFunc(u.Fragment, unicode.IsControl) || (!PublicHost(u.Hostname()) && !LocalHost(u.Hostname())) {
		return nil, ErrPolicy
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, ErrPolicy
		}
	}
	u.Fragment, u.RawFragment = "", ""
	return u, nil
}

func ValidUserAgent(ua string) bool {
	return len(ua) <= 256 && !strings.ContainsFunc(ua, unicode.IsControl)
}

func PublicSubscriptionURL(raw, ua string) (*url.URL, error) {
	u, err := SubscriptionURL(raw)
	if err != nil || !ValidUserAgent(ua) || !PublicHost(u.Hostname()) {
		return nil, ErrPolicy
	}
	return u, nil
}

func ValidProbeURL(raw string) bool {
	_, err := PublicSubscriptionURL(raw, "")
	return err == nil && len(raw) <= 2048 && strings.TrimSpace(raw) == raw
}
