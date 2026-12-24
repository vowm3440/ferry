package app

import "ferry/internal/spec"

type TunSettings struct {
	Stack       string   `json:"stack"`
	StrictRoute bool     `json:"strictRoute"`
	DNSMode     string   `json:"dnsMode,omitempty"`
	Excludes    []string `json:"excludes"`
	MTU         uint32   `json:"mtu"`
	FakeIP      bool     `json:"fakeIp"`
}

type DNSSettings struct {
	Remote       string           `json:"remote"`
	Direct       string           `json:"direct"`
	Strategy     string           `json:"strategy"`
	Servers      []spec.DNSServer `json:"servers,omitempty"`
	Rules        []spec.DNSRule   `json:"rules,omitempty"`
	Hosts        []spec.HostEntry `json:"hosts,omitempty"`
	FakeIPFilter []string         `json:"fakeIpFilter,omitempty"`
	AutoDHCPDNS  bool             `json:"autoDhcpDns,omitempty"`
}

type NetworkScene struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Enabled           bool     `json:"enabled"`
	IsDefault         bool     `json:"isDefault,omitempty"`
	SSIDs             []string `json:"ssids"`
	Subnets           []string `json:"subnets"`
	Gateways          []string `json:"gateways"`
	ProxyMode         string   `json:"proxyMode,omitempty"`
	PrimaryOutbound   string   `json:"primaryOutbound,omitempty"`
	ToggleRuleSetIDs  []string `json:"toggleRuleSetIds,omitempty"`
	EnableIntranetDNS *bool    `json:"enableIntranetDns,omitempty"`
}

type SettingsValue struct {
	AutoStart               bool                    `json:"autoStart"`
	AutoStartCore           bool                    `json:"autoStartCore,omitempty"`
	StartMinimized          bool                    `json:"startMinimized"`
	Lightweight             bool                    `json:"lightweight"`
	Language                string                  `json:"language"`
	Theme                   string                  `json:"theme"`
	MixedPort               int                     `json:"mixedPort"`
	AllowLAN                bool                    `json:"allowLan"`
	ExtraInbounds           []spec.PortBinding      `json:"extraInbounds,omitempty"`
	SysProxyOnStart         bool                    `json:"sysProxyOnStart"`
	Tun                     TunSettings             `json:"tun"`
	DNS                     DNSSettings             `json:"dns"`
	AdFiltering             *spec.AdFilteringConfig `json:"adFiltering,omitempty"`
	BlockQUIC               bool                    `json:"blockQuic,omitempty"`
	BlockWebRTC             bool                    `json:"blockWebRtc,omitempty"`
	DefaultInterface        string                  `json:"defaultInterface,omitempty"`
	XrayBridge              spec.XrayBridgeConfig   `json:"xrayBridge,omitempty"`
	OMHYBridge              spec.XrayBridgeConfig   `json:"omhyBridge,omitempty"`
	OMHYBundledReady        bool                    `json:"omhyBundledReady,omitempty"`
	omhyBridgeOmitted       bool
	adFilteringOmitted      bool
	AutoSceneEnabled        bool           `json:"autoSceneEnabled,omitempty"`
	Scenes                  []NetworkScene `json:"scenes,omitempty"`
	RuleSetAutoUpdate       bool           `json:"ruleSetAutoUpdate"`
	RuleSetUpdateHours      int            `json:"ruleSetUpdateHours,omitempty"`
	GitHubMirror            string         `json:"githubMirror,omitempty"`
	SubscriptionUA          string         `json:"subscriptionUA"`
	SubscriptionUpdateHours int            `json:"subscriptionUpdateHours"`
	LogLevel                string         `json:"logLevel"`
	UpdateChannel           string         `json:"updateChannel"`
	ClashAPIMode            string         `json:"clashApiMode"`
}
