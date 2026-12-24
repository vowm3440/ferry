package telemetry

import "time"

type AdBlockEvent struct {
	Time     time.Time `json:"time"`
	Domain   string    `json:"domain"`
	Layer    string    `json:"layer"`
	Category string    `json:"category"`
}

type AdBlockedDomain struct {
	Domain    string    `json:"domain"`
	Count     uint64    `json:"count"`
	LastSeen  time.Time `json:"lastSeen"`
	LastLayer string    `json:"lastLayer"`
}

type AdFilterSnapshot struct {
	Mode           string            `json:"mode"`
	Categories     []string          `json:"categories"`
	DNSBlocked     uint64            `json:"dnsBlocked"`
	RouteBlocked   uint64            `json:"routeBlocked"`
	TotalBlocked   uint64            `json:"totalBlocked"`
	Recent         []AdBlockEvent    `json:"recent"`
	TopDomains     []AdBlockedDomain `json:"topDomains"`
	OverflowEvents uint64            `json:"overflowEvents"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

type AdListImportPreview struct {
	BlockImported int      `json:"blockImported"`
	AllowImported int      `json:"allowImported"`
	Ignored       int      `json:"ignored"`
	Rejected      int      `json:"rejected"`
	Samples       []string `json:"samples,omitempty"`
	BlockDomains  []string `json:"blockDomains,omitempty"`
	AllowDomains  []string `json:"allowDomains,omitempty"`
}

type AdListImportCommitResult struct {
	BlockImported int `json:"blockImported"`
	AllowImported int `json:"allowImported"`
}
