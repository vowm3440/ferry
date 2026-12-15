package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ferry/internal/core/auxbridge"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
)

const exitProbeMaxBody = 64 << 10

var exitProbeEndpoints = []struct {
	name string
	url  string
}{
	{name: "ipwho.is", url: "https://ipwho.is/"},
	{name: "ip.sb", url: "https://api.ip.sb/geoip"},
}

// InspectExit probes a single node's real egress IP, ASN, and geolocation
// directly through its sing-box outbound without altering active selections.
func (h *Host) InspectExit(ctx context.Context, nodeID string) (telemetry.ExitInfo, error) {
	running := h.active()
	if running == nil {
		return telemetry.ExitInfo{}, errStopped
	}
	if !running.nodes[nodeID] {
		return telemetry.ExitInfo{}, userError("待体检节点不存在")
	}
	out, ok := running.box.Outbound().Outbound(nodeID)
	if !ok {
		return telemetry.ExitInfo{}, userError("当前节点未注册出站实例")
	}
	transport := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			return out.DialContext(dctx, network, M.ParseSocksaddr(addr))
		},
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 6 * time.Second,
		DisableKeepAlives:     true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 8 * time.Second, Transport: transport}
	return h.probeExit(ctx, client, nodeID)
}

func (h *Host) probeExit(ctx context.Context, client *http.Client, nodeID string) (telemetry.ExitInfo, error) {
	var failures []string
	var cause string
	for _, ep := range exitProbeEndpoints {
		if ctx.Err() == context.Canceled {
			return telemetry.ExitInfo{}, errCanceled
		}
		info, err := queryExitEndpoint(ctx, client, nodeID, ep.name, ep.url)
		if err == nil && info.IP != "" {
			return info, nil
		}
		if ctx.Err() == context.Canceled {
			return telemetry.ExitInfo{}, errCanceled
		}
		reason := exitFailureReason(err)
		failures = append(failures, ep.name+"（"+reason+"）")
		if cause == "" || cause == unknownExitFailure {
			cause = reason
		}
		if ctx.Err() != nil {
			break
		}
	}
	h.logs.WriteMessage(log.LevelWarn, "出口体检失败："+strings.Join(failures, "，"))
	return telemetry.ExitInfo{}, userError("无法通过该节点探测落地出口 IP：" + cause)
}

const unknownExitFailure = "请确认节点连通性"

type exitHTTPStatus int

func (s exitHTTPStatus) Error() string { return fmt.Sprintf("体检服务返回 HTTP %d", s) }

// Only fixed descriptions and numeric HTTP statuses may leave the probe.
// The original error can include request URLs, credentials and private DNS names.
func exitFailureReason(err error) string {
	if err == nil {
		return "体检服务未返回出口 IP"
	}
	if status, ok := errors.AsType[exitHTTPStatus](err); ok {
		return status.Error()
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return "DNS 解析失败"
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return "握手或连接超时"
	}
	switch {
	case errors.Is(err, syscall.EMSGSIZE), errors.Is(err, syscall.Errno(10040)):
		return "UDP 数据包过大，请检查路径 MTU"
	case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.Errno(10061)):
		return "连接被拒绝"
	}
	if reason := auxbridge.NetworkDiagnostic(err.Error()); reason != "" {
		return reason
	}
	return unknownExitFailure
}

func queryExitEndpoint(ctx context.Context, client *http.Client, nodeID, source, endpoint string) (telemetry.ExitInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return telemetry.ExitInfo{}, err
	}
	req.Header.Set("User-Agent", "Ferry-ExitProbe/1.0")
	req.Header.Set("Accept", "application/json")
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return telemetry.ExitInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return telemetry.ExitInfo{}, exitHTTPStatus(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, exitProbeMaxBody))
	if err != nil {
		return telemetry.ExitInfo{}, err
	}
	return parseExitPayload(body, nodeID, source, int(time.Since(started).Milliseconds()))
}

func parseExitPayload(body []byte, nodeID, source string, latencyMs int) (telemetry.ExitInfo, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return telemetry.ExitInfo{}, err
	}
	if okVal, exists := raw["success"].(bool); exists && !okVal {
		return telemetry.ExitInfo{}, fmt.Errorf("probe unsuccessful")
	}
	info := telemetry.ExitInfo{
		NodeID:      nodeID,
		IP:          strField(raw, "ip"),
		Country:     strField(raw, "country"),
		CountryCode: firstNonEmpty(strField(raw, "country_code"), strField(raw, "countryCode")),
		Region:      firstNonEmpty(strField(raw, "region"), strField(raw, "regionName")),
		City:        strField(raw, "city"),
		Org:         firstNonEmpty(strField(raw, "organization"), strField(raw, "isp"), strField(raw, "org")),
		LatencyMs:   latencyMs,
		Source:      source,
	}
	info.ASN, info.Org = extractExitASNOrg(raw, info.Org)
	return info, nil
}

func extractExitASNOrg(raw map[string]any, fallbackOrg string) (string, string) {
	asn, org := "", fallbackOrg
	if conn, ok := raw["connection"].(map[string]any); ok {
		asn = formatASNValue(conn["asn"])
		org = firstNonEmpty(strField(conn, "isp"), strField(conn, "org"), org)
	}
	if asn == "" {
		asn = formatASNValue(raw["asn"])
	}
	return asn, org
}

func formatASNValue(v any) string {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return "AS" + strconv.Itoa(int(n))
		}
	case string:
		s := strings.TrimSpace(n)
		if s != "" && !strings.HasPrefix(strings.ToUpper(s), "AS") {
			return "AS" + s
		}
		return s
	}
	return ""
}

func strField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
