package spec

import (
	"errors"
	"ferry/internal/spec/policy"
	"ferry/internal/xraypin"
	"net/netip"
	"strings"
	"unicode"
)

func (s RunSpec) validateDNSRouting() error {
	if len(s.DNS.Servers) > MaxDNSServers {
		return errors.New("自定义 DNS 服务器数量超过限制")
	}
	servers := map[string]bool{"direct": true, "remote": true}
	for _, srv := range s.DNS.Servers {
		if err := validateDNSServer(srv, servers); err != nil {
			return err
		}
		servers[srv.ID] = true
	}
	if err := s.validateDNSHosts(); err != nil {
		return err
	}
	if err := s.validateFakeIPFilter(); err != nil {
		return err
	}
	if err := s.validateDHCPIntranet(); err != nil {
		return err
	}
	return s.validateDNSRules(servers)
}

func (s RunSpec) validateDHCPIntranet() error {
	if len(s.DNS.DHCPIntranet) > 16 {
		return errors.New("DHCP 自动内网分流 DNS 条目超过限制")
	}
	for _, entry := range s.DNS.DHCPIntranet {
		addr, err := netip.ParseAddr(strings.TrimSpace(entry.ServerIP))
		if err != nil || addr.Zone() != "" || addr.Is4In6() {
			return errors.New("DHCP 内网 DNS 服务器地址无效")
		}
		if len(entry.Suffixes) == 0 || len(entry.Suffixes) > 32 {
			return errors.New("DHCP 内网域名后缀列表无效")
		}
		for _, suffix := range entry.Suffixes {
			trimmed := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(suffix)), ".")
			if trimmed == "" || !policy.Host(trimmed) {
				return errors.New("DHCP 内网域名后缀格式无效")
			}
		}
	}
	return nil
}

func ValidateBridge(name string, cfg XrayBridgeConfig) error {
	if cfg.Enabled && cfg.Disabled {
		return errors.New(name + " 辅核桥接不能同时处于启用与禁用状态")
	}
	if len(cfg.BinaryPath) > 1024 || strings.ContainsFunc(cfg.BinaryPath, unicode.IsControl) {
		return errors.New(name + " 辅核路径无效")
	}
	if cfg.SHA256 != "" && !validHex64(cfg.SHA256) {
		return errors.New(name + " 辅核 SHA-256 必须为 64 位小写十六进制哈希")
	}
	if cfg.Enabled {
		if _, err := xraypin.ValidatePath(cfg.BinaryPath); err != nil || cfg.SHA256 == "" {
			return errors.New("启用 " + name + " 辅核桥接前必须选择本地可执行文件的绝对路径并锁定 SHA-256")
		}
	}
	return nil
}

func validHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9') && !(c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (s RunSpec) validateFakeIPFilter() error {
	if len(s.DNS.FakeIPFilter) > MaxRuleItems {
		return errors.New("免 FakeIP 排除域名数量超过限制")
	}
	for _, item := range s.DNS.FakeIPFilter {
		if !validRuleText(item, 253) || !validRuleDomain(item) {
			return errors.New("免 FakeIP 排除域名格式无效")
		}
	}
	return nil
}

func (s RunSpec) validateDNSHosts() error {
	if len(s.DNS.Hosts) > MaxDNSHosts {
		return errors.New("静态 Hosts 条目数量超过限制")
	}
	seen := make(map[string]bool, len(s.DNS.Hosts))
	for _, entry := range s.DNS.Hosts {
		domain := strings.ToLower(strings.TrimSpace(entry.Domain))
		if domain == "" || !policy.Host(domain) || seen[domain] {
			return errors.New("静态 Hosts 域名无效或重复")
		}
		if _, err := netip.ParseAddr(domain); err == nil {
			return errors.New("静态 Hosts 键必须是域名，不能是 IP 地址")
		}
		if len(entry.IPs) == 0 || len(entry.IPs) > 16 {
			return errors.New("每条静态 Hosts 须包含 1 到 16 个有效 IP")
		}
		for _, rawIP := range entry.IPs {
			addr, err := netip.ParseAddr(strings.TrimSpace(rawIP))
			if err != nil || addr.Zone() != "" || addr.Is4In6() {
				return errors.New("静态 Hosts 包含无效的 IP 地址")
			}
		}
		seen[domain] = true
	}
	return nil
}

func validateDNSServer(srv DNSServer, seen map[string]bool) error {
	if !validID(srv.ID) || seen[srv.ID] || !validLabel(srv.Name) {
		return errors.New("自定义 DNS 服务器标识或名称无效、重复")
	}
	if !validDNS(srv.Address) {
		return errors.New("DNS 仅支持使用 IP 地址的 HTTPS、TLS、TCP 或 UDP 服务器")
	}
	if srv.Detour != "" && !oneOf(srv.Detour, "direct", "proxy") {
		return errors.New("自定义 DNS 出口设置无效")
	}
	return nil
}

func (s RunSpec) validateDNSRules(servers map[string]bool) error {
	if len(s.DNS.Rules) > MaxDNSRules {
		return errors.New("分流 DNS 规则数量超过限制")
	}
	seen := make(map[string]bool, len(s.DNS.Rules))
	for _, r := range s.DNS.Rules {
		if seen[r.ID] {
			return errors.New("分流 DNS 规则标识重复")
		}
		if err := s.validateDNSRule(r, servers); err != nil {
			return err
		}
		seen[r.ID] = true
	}
	return nil
}

func (s RunSpec) validateDNSRule(r DNSRule, servers map[string]bool) error {
	if !validID(r.ID) || !validLabel(r.Name) {
		return errors.New("分流 DNS 规则标识或名称无效")
	}
	if !servers[r.Server] {
		return errors.New("分流 DNS 规则目标服务器不存在")
	}
	if len(r.Domains) == 0 || len(r.Domains) > MaxRuleItems {
		return errors.New("分流 DNS 规则须包含 1 到 256 个域名或规则集")
	}
	for _, item := range r.Domains {
		if err := s.validateDNSDomain(item); err != nil {
			return err
		}
	}
	return nil
}

func (s RunSpec) validateDNSDomain(item string) error {
	if !validRuleText(item, 253) {
		return errors.New("分流 DNS 域名条件无效")
	}
	lower := strings.ToLower(item)
	if strings.HasPrefix(lower, "geoip:") {
		return errors.New("分流 DNS 规则仅支持域名或域名规则集，不支持 geoip")
	}
	if _, ok := s.RuleSetID(item); ok {
		return nil
	}
	if strings.HasPrefix(lower, "geosite:") || strings.HasPrefix(lower, CustomRuleSetPrefix) {
		return errors.New("分流 DNS 引用的规则集不存在")
	}
	if !validRuleDomain(item) {
		return errors.New("分流 DNS 域名格式无效")
	}
	return nil
}
