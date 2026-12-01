// Package telemetry contains credential-free control-plane data contracts.
package telemetry

type Connection struct {
	ID          string   `json:"id"`
	Process     string   `json:"process"`
	ProcessPath string   `json:"processPath"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Network     string   `json:"network,omitempty"`
	Inbound     string   `json:"inbound,omitempty"`
	RuleName    string   `json:"ruleName"`
	RuleID      string   `json:"ruleId,omitempty"`
	RuleDetail  string   `json:"ruleDetail,omitempty"`
	Action      string   `json:"action"`
	OutboundTag string   `json:"outboundTag"`
	Chain       []string `json:"chain"`
	Up          int64    `json:"up"`
	Down        int64    `json:"down"`
	StartAt     int64    `json:"startAt"`
}

type LogEntry struct {
	Seq     int64  `json:"seq"`
	Time    int64  `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

type LogRequest struct {
	After int64 `json:"after"`
	Limit int   `json:"limit"`
}

type ExitInfo struct {
	NodeID      string `json:"nodeId"`
	IP          string `json:"ip"`
	Country     string `json:"country,omitempty"`
	CountryCode string `json:"countryCode,omitempty"`
	Region      string `json:"region,omitempty"`
	City        string `json:"city,omitempty"`
	ASN         string `json:"asn,omitempty"`
	Org         string `json:"org,omitempty"`
	LatencyMs   int    `json:"latencyMs"`
	Source      string `json:"source,omitempty"`
}
