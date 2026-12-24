// Package spec defines the restricted, version-independent core input.
// It deliberately imports no sing-box packages so the GUI stays lightweight.
package spec

import "encoding/json"

const (
	MaxBytes            = 4 << 20
	MaxNodes            = 1024
	MaxGroups           = 128
	MaxRules            = 2048
	MaxRuleItems        = 256
	MaxAppGroups        = 128
	MaxExpandedRuleApps = 1024
	MaxTotalRuleApps    = 16384
	MaxCustomRuleSets   = 64
	MaxDNSServers       = 32
	MaxDNSRules         = 128
	MaxDNSHosts         = 256
	MaxDetourHops       = 4
	MaxExtraInbounds    = 16
	MaxAdAllowDomains   = 4096
	MaxAdBlockDomains   = 8192
	MaxAdCustomLists    = 64
)

type RunSpec struct {
	Nodes       []Node             `json:"nodes"`
	Groups      []Group            `json:"groups"`
	AppGroups   []AppGroup         `json:"appGroups,omitempty"`
	RuleSets    []RuleSet          `json:"ruleSets,omitempty"`
	AdFiltering *AdFilteringConfig `json:"adFiltering,omitempty"`
	Rules       []Rule             `json:"rules"`
	Route       RouteOptions       `json:"route,omitempty"`
	XrayBridge  XrayBridgeConfig   `json:"xrayBridge,omitempty"`
	OMHYBridge  XrayBridgeConfig   `json:"omhyBridge,omitempty"`
	DNS         DNS                `json:"dns"`
	Inbound     Inbound            `json:"inbound"`
	Mode        string             `json:"mode"`
	Log         Log                `json:"log"`
}

// XrayBridgeConfig pins a sandboxed local auxiliary executable. Xray and
// oh-my-hysteria use separate instances so their pins cannot be interchanged.
type XrayBridgeConfig struct {
	Enabled    bool   `json:"enabled,omitempty"`
	Disabled   bool   `json:"disabled,omitempty"`
	BinaryPath string `json:"binaryPath,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}

type DHCPIntranetRule struct {
	Interface string   `json:"interface,omitempty"`
	ServerIP  string   `json:"serverIp"`
	Suffixes  []string `json:"suffixes"`
}

type RouteOptions struct {
	BlockQUIC        bool   `json:"blockQuic,omitempty"`
	BlockWebRTC      bool   `json:"blockWebRtc,omitempty"`
	DefaultInterface string `json:"defaultInterface,omitempty"`
}

type RuleSet struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	AutoUpdate  bool   `json:"autoUpdate,omitempty"`
	UpdateHours int    `json:"updateHours,omitempty"`
}

type AdFilterList struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Enabled     bool   `json:"enabled"`
	AutoUpdate  bool   `json:"autoUpdate,omitempty"`
	UpdateHours int    `json:"updateHours,omitempty"`
}

type AdFilteringConfig struct {
	Mode               string         `json:"mode,omitempty"`
	Categories         []string       `json:"categories"`
	AllowDomains       []string       `json:"allowDomains,omitempty"`
	CustomBlockDomains []string       `json:"customBlockDomains,omitempty"`
	CustomLists        []AdFilterList `json:"customLists,omitempty"`
}

type Node struct {
	ID       string          `json:"id"`
	Tag      string          `json:"tag"`
	Alias    string          `json:"alias,omitempty"`
	Detour   string          `json:"detour,omitempty"`
	Outbound json.RawMessage `json:"outbound"`
}

func (n Node) DisplayName() string {
	if n.Alias != "" {
		return n.Alias
	}
	return n.Tag
}

type Group struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Members        []string `json:"members"`
	TestURL        string   `json:"testUrl"`
	Interval       string   `json:"interval"`
	Tolerance      uint16   `json:"tolerance,omitempty"`
	InterruptExist bool     `json:"interruptExist,omitempty"`
	StickyFallback bool     `json:"stickyFallback,omitempty"`
	MatchRegex     string   `json:"matchRegex,omitempty"`
	ExcludeRegex   string   `json:"excludeRegex,omitempty"`
	SourceSubIDs   []string `json:"sourceSubIds,omitempty"`
}

type Rule struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Enabled       bool     `json:"enabled"`
	Apps          []string `json:"apps"`
	Hosts         []string `json:"hosts"`
	Ports         []string `json:"ports"`
	Network       string   `json:"network"`
	Action        string   `json:"action"`
	TargetID      string   `json:"targetId,omitempty"`
	ResolveBefore bool     `json:"resolveBefore"`
	Pinned        bool     `json:"pinned,omitempty"`
}

type AppGroup struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Apps []string `json:"apps"`
}

type DNSServer struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	Detour     string `json:"detour,omitempty"`
	IsIntranet bool   `json:"isIntranet,omitempty"`
}

type DNSRule struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Domains []string `json:"domains"`
	Server  string   `json:"server"`
}

type HostEntry struct {
	Domain string   `json:"domain"`
	IPs    []string `json:"ips"`
}

type DNS struct {
	Mode         string             `json:"mode"`
	Remote       string             `json:"remote"`
	Direct       string             `json:"direct"`
	Strategy     string             `json:"strategy"`
	Servers      []DNSServer        `json:"servers,omitempty"`
	Rules        []DNSRule          `json:"rules,omitempty"`
	Hosts        []HostEntry        `json:"hosts,omitempty"`
	FakeIPFilter []string           `json:"fakeIpFilter,omitempty"`
	AutoDHCPDNS  bool               `json:"autoDhcpDns,omitempty"`
	DHCPIntranet []DHCPIntranetRule `json:"dhcpIntranet,omitempty"`
}

type PortBinding struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Port     uint16 `json:"port"`
	AllowLAN bool   `json:"allowLan"`
	Target   string `json:"target"`
	Enabled  bool   `json:"enabled"`
}

type Inbound struct {
	MixedPort     uint16        `json:"mixedPort"`
	AllowLAN      bool          `json:"allowLan"`
	Tun           Tun           `json:"tun"`
	ExtraInbounds []PortBinding `json:"extraInbounds,omitempty"`
}

type Tun struct {
	Enabled     bool     `json:"enabled"`
	Stack       string   `json:"stack"`
	StrictRoute bool     `json:"strictRoute"`
	DNSMode     string   `json:"dnsMode,omitempty"`
	Excludes    []string `json:"excludes"`
	MTU         uint32   `json:"mtu"`
}

type Log struct {
	Level string `json:"level"`
}
