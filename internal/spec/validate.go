package spec

import (
	"errors"
	"ferry/internal/safefetch"
	"ferry/internal/spec/policy"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func (s RunSpec) validateSettings() error {
	if err := validateTun(s.Inbound.Tun); err != nil {
		return err
	}
	if s.Route.DefaultInterface != "" && (len(s.Route.DefaultInterface) > 128 || strings.ContainsFunc(s.Route.DefaultInterface, unicode.IsControl)) {
		return errors.New("物理出口网卡名称无效")
	}
	if err := ValidateBridge("Xray", s.XrayBridge); err != nil {
		return err
	}
	if err := ValidateBridge("oh-my-hysteria", s.OMHYBridge); err != nil {
		return err
	}
	if s.Inbound.MixedPort == 0 {
		return errors.New("混合代理端口必须在 1 到 65535 之间")
	}
	if !oneOf(s.Mode, "rule", "global", "direct") {
		return errors.New("代理模式无效")
	}
	if !oneOf(s.Log.Level, "trace", "debug", "info", "warn", "error", "fatal", "panic") {
		return errors.New("日志级别无效")
	}
	if !oneOf(s.DNS.Mode, "fakeip", "redirhost") || !oneOf(s.DNS.Strategy, "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only", "as_is") {
		return errors.New("DNS 模式或解析策略无效")
	}
	if !validDNS(s.DNS.Remote) || !validDNS(s.DNS.Direct) {
		return errors.New("DNS 仅支持 local 或合法的 HTTPS、H3、QUIC、TLS、TCP、UDP 服务器")
	}
	return nil
}

func validateTun(t Tun) error {
	if t.Stack != "" && !oneOf(t.Stack, "mixed", "system", "gvisor") {
		return errors.New("TUN 协议栈无效")
	}
	if t.DNSMode != "" && !oneOf(t.DNSMode, "hijack", "native", "disabled") {
		return errors.New("TUN DNS 模式仅支持 hijack、native 或 disabled")
	}
	if t.MTU != 0 && (t.MTU < 1280 || t.MTU > 65535) {
		return errors.New("TUN MTU 必须在 1280 到 65535 之间")
	}
	if len(t.Excludes) > 256 {
		return errors.New("TUN 排除网段数量超过限制")
	}
	for _, entry := range t.Excludes {
		prefix, err := netip.ParsePrefix(entry)
		if err != nil || prefix.Addr().Zone() != "" {
			return errors.New("TUN 排除网段必须是有效的 IP CIDR")
		}
	}
	return nil
}

// validDNS accepts "local" or a bounded encrypted/plain DNS URL (IP or domain).
func validDNS(value string) bool {
	if value == "local" {
		return true
	}
	u, err := url.Parse(value)
	if err != nil || len(value) > 2048 || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return false
	}
	if !oneOf(u.Scheme, "https", "h3", "quic", "tls", "tcp", "udp") {
		return false
	}
	host := u.Hostname()
	if _, err := netip.ParseAddr(host); err != nil {
		if !oneOf(u.Scheme, "https", "h3", "quic", "tls") || !policy.Host(host) {
			return false
		}
	}
	if u.Port() != "" {
		port, err := strconv.Atoi(u.Port())
		if err != nil || port < 1 || port > 65535 {
			return false
		}
	}
	if !oneOf(u.Scheme, "https", "h3") && u.Path != "" {
		return false
	}
	return !strings.ContainsAny(u.Host, "\\%")
}

func (s RunSpec) validateGroups(ids map[string]bool, dynamicMemberLimit int, detours map[string]string) error {
	groups := make(map[string]Group)
	for _, group := range s.Groups {
		if !validID(group.ID) || ids[group.ID] || !validLabel(group.Name) {
			return errors.New("分组标识或名称无效、重复")
		}
		memberLimit := MaxNodes
		if group.MatchRegex != "" || group.ExcludeRegex != "" || len(group.SourceSubIDs) != 0 {
			memberLimit = dynamicMemberLimit
		}
		if err := validateGroupWithLimit(group, memberLimit); err != nil {
			return err
		}
		ids[group.ID], groups[group.ID] = true, group
	}
	for _, group := range s.Groups {
		seen := make(map[string]bool)
		for _, member := range group.Members {
			if !ids[member] || seen[member] {
				return errors.New("分组包含不存在或重复的成员")
			}
			seen[member] = true
		}
	}
	visiting, depths := make(map[string]bool), make(map[string]int)
	for id := range groups {
		if _, invalid := groupDepth(id, groups, visiting, depths); invalid {
			return errors.New("分组存在循环引用或层级超过限制")
		}
	}
	return validateDetours(detours, ids, groups)
}

func validateGroup(group Group) error {
	return validateGroupWithLimit(group, MaxNodes)
}

func validateGroupWithLimit(group Group, memberLimit int) error {
	if !oneOf(group.Type, "select", "urltest", "fallback") || len(group.Members) == 0 || len(group.Members) > memberLimit {
		return errors.New("分组类型或成员数量无效")
	}
	if group.TestURL != "" && !safefetch.ValidProbeURL(group.TestURL) {
		return errors.New("分组测速须使用不含用户信息的公网 HTTP 或 HTTPS 地址")
	}
	if group.Interval != "" {
		d, err := time.ParseDuration(group.Interval)
		if err != nil || d < time.Minute || d > 24*time.Hour {
			return errors.New("测速间隔必须在 1 分钟到 24 小时之间")
		}
	}
	if group.Tolerance > 60000 {
		return errors.New("分组测速容差无效")
	}
	return validateGroupDynamic(group)
}

func validateGroupDynamic(group Group) error {
	for _, pat := range []string{group.MatchRegex, group.ExcludeRegex} {
		if pat == "" {
			continue
		}
		if len(pat) > 256 || strings.ContainsFunc(pat, unicode.IsControl) {
			return errors.New("分组匹配正则长度超限或含非法字符")
		}
		if _, err := regexp.Compile(pat); err != nil {
			return errors.New("分组匹配正则表达式语法无效")
		}
	}
	if len(group.SourceSubIDs) > 64 {
		return errors.New("分组限定订阅数量超过限制")
	}
	for _, subID := range group.SourceSubIDs {
		if !validID(subID) {
			return errors.New("分组限定订阅标识无效")
		}
	}
	return nil
}

func groupDepth(id string, groups map[string]Group, visiting map[string]bool, depths map[string]int) (int, bool) {
	if visiting[id] {
		return 0, true
	}
	if depth, ok := depths[id]; ok {
		return depth, false
	}
	visiting[id] = true
	depth := 1
	for _, member := range groups[id].Members {
		if _, ok := groups[member]; !ok {
			continue
		}
		child, invalid := groupDepth(member, groups, visiting, depths)
		if invalid {
			return 0, true
		}
		depth = max(depth, child+1)
	}
	visiting[id], depths[id] = false, depth
	return depth, depth > 16
}

func ValidID(value string) bool { return idPattern.MatchString(value) }
func validID(value string) bool { return idPattern.MatchString(value) }
func validLabel(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 256 && !strings.ContainsFunc(value, unicode.IsControl)
}
func oneOf(value string, values ...string) bool {
	for _, candidate := range values {
		if value == candidate {
			return true
		}
	}
	return false
}
