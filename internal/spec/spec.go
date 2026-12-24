package spec

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"ferry/internal/spec/policy"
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
	// exactFields already rejects unknown keys, including case aliases.
	if err := json.Unmarshal(data, &s); err != nil {
		return RunSpec{}, errors.New("配置包含未知字段或字段类型不正确")
	}
	s.NormalizeAdFiltering()
	if s.Rules == nil {
		s.Rules = DefaultRules()
	}
	if err := s.Validate(); err != nil {
		return RunSpec{}, err
	}
	return s, nil
}

type ParsedNode struct {
	ID, Tag, Kind, Detour, Bridge string
	Fields                        map[string]any
}

type ValidatedSpec struct {
	Nodes        []ParsedNode
	canonical    RunSpec
	expandedApps map[string][]string
}

// ExpandedRuleApps returns the validated process matcher alternatives for a rule.
func (v *ValidatedSpec) ExpandedRuleApps(ruleID string) []string {
	return slices.Clone(v.expandedApps[ruleID])
}

func (s RunSpec) ValidateAndParse() (*ValidatedSpec, error) {
	s = s.Clone()
	s.NormalizeAdFiltering()
	result := &ValidatedSpec{canonical: s}
	if err := s.validate(MaxNodes, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (s RunSpec) Validate() error {
	return s.validate(MaxNodes, nil)
}

// ValidateDeclaration checks the complete editable graph in an app archive.
// Multiple individually bounded feeds may supply hidden nodes. Dynamic groups
// can match those nodes before projection. Core input always uses Validate.
func (s RunSpec) ValidateDeclaration() error {
	return s.validate(max(MaxNodes, len(s.Nodes)+1), nil)
}

func (s RunSpec) validate(dynamicMemberLimit int, result *ValidatedSpec) error {
	if len(s.Nodes) > dynamicMemberLimit || len(s.Groups) > MaxGroups {
		return errors.New("节点或分组数量超过限制")
	}
	if err := s.validateSettings(); err != nil {
		return err
	}
	if err := s.validateAdFiltering(); err != nil {
		return err
	}
	ids := map[string]bool{"__direct": true, "__block": true}
	if err := s.validateGraph(ids, dynamicMemberLimit, result); err != nil {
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
	return s.validateRules(result)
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
	return cfg.validateGraph(ids, MaxNodes, nil)
}

func (s RunSpec) validateGraph(ids map[string]bool, memberLimit int, result *ValidatedSpec) error {
	if result != nil {
		result.Nodes = make([]ParsedNode, len(s.Nodes))
		result.canonical.Nodes = slices.Clone(s.Nodes)
	}
	detours := make(map[string]string)
	for index, node := range s.Nodes {
		if !validID(node.ID) || node.ID == "proxy" || ids[node.ID] || !validLabel(node.Tag) {
			return errors.New("节点标识或名称无效、重复")
		}
		if node.Alias != "" && !validLabel(node.Alias) {
			return errors.New("节点别名无效")
		}
		ids[node.ID] = true
		fields, encoded, err := policy.ParseSanitizedOutbound(node.Outbound)
		if err != nil {
			return err
		}
		embedded, _ := fields["detour"].(string)
		target, err := node.ResolveDetour(embedded)
		if err != nil {
			return err
		}
		kind := fields["type"].(string)
		bridge := policy.OutboundBridge(fields)
		if target != "" {
			if !policy.DetourSupported(kind) || bridge != "" {
				return errors.New("当前节点协议不支持链式前置代理")
			}
			detours[node.ID] = target
		}
		if result != nil {
			result.Nodes[index] = ParsedNode{ID: node.ID, Tag: node.Tag, Kind: kind, Detour: target, Bridge: bridge, Fields: fields}
			result.canonical.Nodes[index].Outbound = encoded
			result.canonical.Nodes[index].Alias = ""
		}
	}
	return s.validateGroups(ids, memberLimit, detours)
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
