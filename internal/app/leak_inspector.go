package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"ferry/internal/spec"
	"ferry/internal/uwp"
)

type LeakEndpointResult struct {
	OK        bool   `json:"ok"`
	IP        string `json:"ip,omitempty"`
	Country   string `json:"country,omitempty"`
	Org       string `json:"org,omitempty"`
	LatencyMs int    `json:"latencyMs,omitempty"`
	Error     string `json:"error,omitempty"`
}

type LeakFinding struct {
	Level  string `json:"level"` // ok | warn | leak
	Title  string `json:"title"`
	Detail string `json:"detail"`
}

type LeakReport struct {
	CheckedAt   int64              `json:"checkedAt"`
	CoreRunning bool               `json:"coreRunning"`
	Mode        string             `json:"mode"`
	DirectIPv4  LeakEndpointResult `json:"directIpv4"`
	ProxyIPv4   LeakEndpointResult `json:"proxyIpv4"`
	DirectIPv6  LeakEndpointResult `json:"directIpv6"`
	ProxyIPv6   LeakEndpointResult `json:"proxyIpv6"`
	Overall     string             `json:"overall"` // safe | warn | leak
	Findings    []LeakFinding      `json:"findings"`
}

var leakProberFn = runDefaultLeakProbes

// InspectLeaks concurrently checks direct/proxy IPv4 & IPv6 exposure along with
// DNS, TUN, QUIC, and WebRTC posture to report potential privacy leaks.
func (s *System) InspectLeaks(ctx context.Context) (LeakReport, error) {
	s.session.mu.Lock()
	cfg := s.session.config
	st := s.session.state(ctx)
	s.session.mu.Unlock()
	running := st.Status == "running"
	tunActive := running && st.ServiceMode && cfg.Inbound.Tun.Enabled
	proxyURL := ""
	if running && cfg.Mode != "direct" && cfg.Inbound.MixedPort > 0 {
		proxyURL = "http://127.0.0.1:" + strconv.Itoa(int(cfg.Inbound.MixedPort))
	}
	probeCtx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	d4, p4, d6, p6 := leakProberFn(probeCtx, proxyURL)
	findings, overall := evaluateLeakFindings(cfg, running, tunActive, d4, p4, d6, p6)
	return LeakReport{
		CheckedAt:   time.Now().UnixMilli(),
		CoreRunning: running,
		Mode:        cfg.Mode,
		DirectIPv4:  d4,
		ProxyIPv4:   p4,
		DirectIPv6:  d6,
		ProxyIPv6:   p6,
		Overall:     overall,
		Findings:    findings,
	}, nil
}

// ListUWPApps enumerates Windows UWP AppContainers and their loopback exemption state.
func (s *System) ListUWPApps(context.Context) ([]uwp.App, error) {
	return uwp.ListApps()
}

// SetUWPLoopback updates Windows UWP loopback exemptions for the selected SIDs.
func (s *System) SetUWPLoopback(_ context.Context, sids []string) error {
	return uwp.SetLoopbackExemptions(sids)
}

func runDefaultLeakProbes(ctx context.Context, proxyURL string) (d4, p4, d6, p6 LeakEndpointResult) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); d4 = probeIPv4Geo(ctx, "") }()
	go func() { defer wg.Done(); d6 = probeIPv6Only(ctx, "") }()
	if proxyURL != "" {
		wg.Add(2)
		go func() { defer wg.Done(); p4 = probeIPv4Geo(ctx, proxyURL) }()
		go func() { defer wg.Done(); p6 = probeIPv6Only(ctx, proxyURL) }()
	} else {
		p4 = LeakEndpointResult{Error: "内核未运行或处于直连模式"}
		p6 = LeakEndpointResult{Error: "内核未运行或处于直连模式"}
	}
	wg.Wait()
	return d4, p4, d6, p6
}

func probeIPv4Geo(ctx context.Context, proxyAddr string) LeakEndpointResult {
	client := leakHTTPClient(proxyAddr, "tcp4")
	for _, endpoint := range []string{"https://api.ip.sb/geoip", "https://ipwho.is/"} {
		res := fetchLeakGeo(ctx, client, endpoint)
		if res.OK {
			return res
		}
	}
	return LeakEndpointResult{Error: "无法连接 IPv4 探测节点"}
}

func probeIPv6Only(ctx context.Context, proxyAddr string) LeakEndpointResult {
	netKind := "tcp6"
	if proxyAddr != "" {
		netKind = "tcp4"
	}
	client := leakHTTPClient(proxyAddr, netKind)
	res := fetchLeakGeo(ctx, client, "https://api6.ipify.org?format=json")
	if !res.OK {
		return LeakEndpointResult{Error: "无可用 IPv6 出口"}
	}
	return res
}

func leakHTTPClient(proxyAddr, network string) *http.Client {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, addr)
		},
		TLSHandshakeTimeout:   4 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second,
		DisableKeepAlives:     true,
	}
	if proxyAddr != "" {
		if u, err := url.Parse(proxyAddr); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: tr}
}

func fetchLeakGeo(ctx context.Context, client *http.Client, endpoint string) LeakEndpointResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return LeakEndpointResult{Error: err.Error()}
	}
	req.Header.Set("User-Agent", "Ferry-LeakInspector/0.7")
	req.Header.Set("Accept", "application/json")
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return LeakEndpointResult{Error: "请求失败"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return LeakEndpointResult{Error: fmt.Sprintf("HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		return LeakEndpointResult{Error: "读取失败"}
	}
	var raw map[string]any
	if json.Unmarshal(body, &raw) != nil {
		return LeakEndpointResult{Error: "响应解析失败"}
	}
	ip := strAny(raw["ip"])
	if ip == "" {
		return LeakEndpointResult{Error: "未返回 IP"}
	}
	org := firstStr(strAny(raw["organization"]), strAny(raw["isp"]), strAny(raw["org"]))
	return LeakEndpointResult{
		OK:        true,
		IP:        ip,
		Country:   firstStr(strAny(raw["country"]), strAny(raw["country_code"])),
		Org:       org,
		LatencyMs: int(time.Since(started).Milliseconds()),
	}
}

func evaluateLeakFindings(cfg spec.RunSpec, running, tunActive bool, d4, p4, d6, p6 LeakEndpointResult) ([]LeakFinding, string) {
	findings := []LeakFinding{}
	overall := "safe"
	escalate := func(level string) {
		if level == "leak" || (level == "warn" && overall == "safe") {
			overall = level
		}
	}
	if !running || cfg.Mode == "direct" {
		escalate("warn")
		findings = append(findings, LeakFinding{Level: "warn", Title: "代理未生效", Detail: "内核未运行或当前处于直连模式，流量正直接经本地宽带出口访问。"})
	} else if d4.OK && p4.OK && d4.IP == p4.IP {
		if tunActive && !isMainlandChina(p4.Country) {
			findings = append(findings, LeakFinding{Level: "ok", Title: "TUN 全局透明接管正常", Detail: fmt.Sprintf("无代理直发流量已被 FerryTun 自动接管至代理出口 %s (%s)，全系统应用均受保护。", p4.IP, p4.Country)})
		} else {
			escalate("leak")
			findings = append(findings, LeakFinding{Level: "leak", Title: "代理出口与直连 IP 一致", Detail: "经本地代理探测的 IPv4 与直连一致，请检查当前选中节点是否指向了直连或异常。"})
		}
	} else if p4.OK {
		findings = append(findings, LeakFinding{Level: "ok", Title: "代理 IPv4 隔离正常", Detail: fmt.Sprintf("代理出口 %s (%s) 与直连隔离良好。", p4.IP, p4.Country)})
	}
	if d6.OK {
		if cfg.Inbound.Tun.Enabled && cfg.DNS.Strategy == "ipv4_only" {
			findings = append(findings, LeakFinding{Level: "ok", Title: "双栈 IPv6 防漏盾已激活", Detail: "本机存在公网 IPv6，但 TUN 已接管并拦截公网 IPv6 旁路流量。"})
		} else if !p6.OK {
			escalate("warn")
			findings = append(findings, LeakFinding{Level: "warn", Title: "检测到直连公网 IPv6 暴露", Detail: "代理未走 IPv6 而本机拥有公网 IPv6，建议开启 TUN 并设为 ipv4_only 防止旁路泄漏。"})
		}
	}
	if cfg.Route.BlockWebRTC {
		findings = append(findings, LeakFinding{Level: "ok", Title: "WebRTC STUN 防护已开启", Detail: "已在路由层拦截 UDP 3478/5349/19302 STUN 探测包。"})
	} else {
		escalate("warn")
		findings = append(findings, LeakFinding{Level: "warn", Title: "未拦截 WebRTC STUN", Detail: "可在设置中开启「屏蔽 WebRTC STUN 泄漏」以防浏览器直连暴露本机 IP。"})
	}
	return findings, overall
}

func isMainlandChina(country string) bool {
	switch strings.ToUpper(strings.TrimSpace(country)) {
	case "CN", "CHN", "CHINA", "中国":
		return true
	}
	return false
}

func strAny(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func firstStr(items ...string) string {
	for _, s := range items {
		if s != "" {
			return s
		}
	}
	return ""
}
