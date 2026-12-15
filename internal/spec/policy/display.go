package policy

import "encoding/json"

type OutboundInfo struct {
	Type   string `json:"type"`
	Server string `json:"server"`
	Port   uint16 `json:"-"`
	Detour string `json:"detour"`
	Bridge string `json:"-"`
}

// OutboundDisplay returns the endpoint for labels and summaries. A hopping
// node may have no primary port. Never write its display port back to config.
func OutboundDisplay(raw json.RawMessage) (OutboundInfo, error) {
	var o struct {
		OutboundInfo
		ServerPort *float64 `json:"server_port"`
		Ports      []string `json:"server_ports"`
		Encryption string   `json:"encryption"`
		Transport  struct {
			Type string `json:"type"`
		} `json:"transport"`
	}
	if err := json.Unmarshal(raw, &o); err != nil {
		return OutboundInfo{}, err
	}
	o.Bridge = bridgeFor(o.Type, o.Transport.Type, o.Encryption)
	// Match validPortSpec even for integral JSON numbers such as 443.0 or 4.43e2.
	if o.ServerPort != nil {
		if !integer(*o.ServerPort, 1, 65535) {
			return OutboundInfo{}, errOutbound
		}
		o.Port = uint16(*o.ServerPort)
	} else if (o.Type == "hysteria2" || o.Type == "oh-my-hysteria") && len(o.Ports) > 0 {
		if first, ok := parsePortRange(o.Ports[0]); ok {
			o.Port = uint16(first.first)
		}
	}
	return o.OutboundInfo, nil
}
