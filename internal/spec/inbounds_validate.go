package spec

import "errors"

func (s RunSpec) validateExtraInbounds(ids map[string]bool) error {
	if len(s.Inbound.ExtraInbounds) > MaxExtraInbounds {
		return errors.New("额外入站端口数量超过限制（最多 16 条）")
	}
	seenID := make(map[string]bool, len(s.Inbound.ExtraInbounds))
	usedPorts := map[uint16]bool{s.Inbound.MixedPort: true}
	for _, binding := range s.Inbound.ExtraInbounds {
		if err := s.validatePortBinding(binding, ids, seenID, usedPorts); err != nil {
			return err
		}
	}
	return nil
}

func (s RunSpec) validatePortBinding(b PortBinding, ids, seenID map[string]bool, usedPorts map[uint16]bool) error {
	if !validID(b.ID) || seenID[b.ID] || !validLabel(b.Name) {
		return errors.New("额外入站标识或名称无效、重复")
	}
	seenID[b.ID] = true
	if b.Port < 1024 || b.Port > 65535 {
		return errors.New("额外入站端口必须在 1024 到 65535 之间")
	}
	if b.Enabled {
		if usedPorts[b.Port] {
			return errors.New("额外入站端口与主混合端口或其他已启用端口重复")
		}
		usedPorts[b.Port] = true
	}
	if !s.validPortBindingTarget(b.Target, ids) {
		return errors.New("额外入站绑定的目标节点或分组不存在")
	}
	return nil
}

func (s RunSpec) validPortBindingTarget(target string, ids map[string]bool) bool {
	if target == "direct" || target == "block" {
		return true
	}
	if target == "" || target == "__direct" || target == "__block" {
		return false
	}
	if target == "proxy" && len(s.Groups) == 0 && len(s.Nodes) > 0 {
		return true
	}
	return ids[target]
}
