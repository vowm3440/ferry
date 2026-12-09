package spec

import (
	"bytes"
	"encoding/json"
	"errors"
	"ferry/internal/spec/policy"
	"reflect"
)

func Default() RunSpec {
	return RunSpec{
		Nodes: []Node{}, Groups: []Group{}, AppGroups: []AppGroup{}, Rules: DefaultRules(),
		DNS:     DNS{Mode: "fakeip", Remote: "https://1.1.1.1/dns-query", Direct: "https://223.5.5.5/dns-query", Strategy: "prefer_ipv4"},
		Inbound: Inbound{MixedPort: 7890, Tun: Tun{Stack: "mixed", StrictRoute: true, Excludes: []string{}, MTU: 1500}},
		Mode:    "rule", Log: Log{Level: "info"},
	}
}

func Decode(data []byte) (RunSpec, error) {
	if len(data) > MaxBytes {
		return RunSpec{}, errors.New("配置超过大小限制")
	}
	if err := policy.CheckJSON(data, 16); err != nil {
		return RunSpec{}, err
	}
	if !exactFields(data, reflect.TypeFor[RunSpec]()) {
		return RunSpec{}, errors.New("配置包含未知字段或字段名称不正确")
	}
	s := Default()
	// JSON arrays reuse existing elements; a user rule must not inherit Pinned
	// or conditions from a built-in default whose optional fields are omitted.
	s.Rules = nil
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return RunSpec{}, errors.New("配置包含未知字段或字段类型不正确")
	}
	if s.Rules == nil {
		s.Rules = DefaultRules()
	}
	if err := s.Validate(); err != nil {
		return RunSpec{}, err
	}
	return s, nil
}

func (s RunSpec) Validate() error {
	if len(s.Nodes) > MaxNodes {
		return errors.New("节点或分组数量超过限制")
	}
	return s.validate(MaxNodes)
}

// ValidateDeclaration checks the complete editable graph in an app archive.
// Multiple individually bounded feeds may supply hidden nodes. Dynamic groups
// can match those nodes before projection. Core input always uses Validate.
func (s RunSpec) ValidateDeclaration() error {
	return s.validate(max(MaxNodes, len(s.Nodes)+1))
}

func (s RunSpec) validate(dynamicMemberLimit int) error {
	if err := s.validateSettings(); err != nil {
		return err
	}
	if len(s.Groups) > MaxGroups {
		return errors.New("节点或分组数量超过限制")
	}
	ids := map[string]bool{"__direct": true, "__block": true}
	if err := s.validateNodes(ids); err != nil {
		return err
	}
	if err := s.validateGroups(ids, dynamicMemberLimit); err != nil {
		return err
	}
	if err := s.validateDetours(); err != nil {
		return err
	}
	if err := s.validateExtraInbounds(ids); err != nil {
		return err
	}
	if err := s.validateAppGroups(); err != nil {
		return err
	}
	if err := s.validateRuleSets(); err != nil {
		return err
	}
	if err := s.validateDNSRouting(); err != nil {
		return err
	}
	return s.validateRules()
}

// ValidateSourceObjects validates immutable subscription fragments. A member
// or detour supplied by a different owner is a terminal vertex here. Every
// runtime configuration still goes through the complete RunSpec.Validate.
func ValidateSourceObjects(nodes []Node, groups []Group, external map[string]bool) error {
	if len(nodes) > MaxNodes || len(groups) > MaxGroups {
		return errors.New("节点或分组数量超过限制")
	}
	cfg := RunSpec{Nodes: nodes, Groups: groups}
	ids := map[string]bool{"__direct": true, "__block": true}
	for id := range external {
		if !ValidID(id) {
			return errors.New("订阅外部引用标识无效")
		}
		ids[id] = true
	}
	if err := cfg.validateNodes(ids); err != nil {
		return err
	}
	if err := cfg.validateGroups(ids, MaxNodes); err != nil {
		return err
	}
	return cfg.validateDetoursWith(external)
}

func (s RunSpec) validateNodes(ids map[string]bool) error {
	for _, node := range s.Nodes {
		if !validID(node.ID) || node.ID == "proxy" || ids[node.ID] || !validLabel(node.Tag) {
			return errors.New("节点标识或名称无效、重复")
		}
		if node.Alias != "" && !validLabel(node.Alias) {
			return errors.New("节点别名无效")
		}
		ids[node.ID] = true
		if _, err := policy.SanitizeOutbound(node.Outbound); err != nil {
			return err
		}
	}
	return nil
}

// DefaultFakeIPFilter returns common Windows/IM/NTP/game domains that work best
// with real IPs even when FakeIP is enabled (avoiding svchost.exe Dnscache issues).
func DefaultFakeIPFilter() []string {
	return []string{
		"*.lan", "*.local", "*.home.arpa",
		"*.msftconnecttest.com", "*.msftncsi.com",
		"time.windows.com", "time.apple.com", "*.ntp.org",
		"*.weixin.qq.com", "*.wx.qq.com", "*.qq.com",
		"*.dingtalk.com", "*.feishu.cn",
		"*.battle.net", "*.steamcontent.com",
		"stun.*",
	}
}
