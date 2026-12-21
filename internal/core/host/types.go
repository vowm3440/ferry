// Package host owns an embedded sing-box instance and its in-process services.
package host

type State struct {
	Status         string `json:"status"`
	Mode           string `json:"mode"`
	UptimeMs       int64  `json:"uptimeMs"`
	MemoryBytes    int64  `json:"memoryBytes"`
	Version        string `json:"version"`
	CoreVersion    string `json:"coreVersion"`
	ServiceMode    bool   `json:"serviceMode"`
	TunEnabled     bool   `json:"tunEnabled"`
	MixedPort      uint16 `json:"mixedPort,omitempty"`
	RestartCount   int    `json:"restartCount"`
	CoreInstanceID string `json:"coreInstanceId,omitempty"`
	StartupDigest  string `json:"startupDigest,omitempty"`
	LogLevel       string `json:"logLevel,omitempty"`
	Error          string `json:"error,omitempty"`
}

type AppUsage struct {
	Name       string `json:"name"`
	TotalBytes int64  `json:"totalBytes"`
	Conns      int    `json:"conns"`
}

type Traffic struct {
	Up          int64      `json:"up"`
	Down        int64      `json:"down"`
	ActiveConns int64      `json:"activeConns"`
	TotalUp     int64      `json:"totalUp"`
	TotalDown   int64      `json:"totalDown"`
	MemoryBytes int64      `json:"memoryBytes"`
	UpHistory   []int64    `json:"upHistory"`
	DownHistory []int64    `json:"downHistory"`
	TopApps     []AppUsage `json:"topApps,omitempty"`
}
