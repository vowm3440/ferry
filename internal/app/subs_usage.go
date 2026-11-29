package app

import (
	"encoding/base64"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ferry/internal/spec"
)

type detectedUsage struct {
	usedBytes      int64
	totalBytes     int64
	remainingBytes int64
	uploadBytes    int64
	downloadBytes  int64
	expiresAt      int64
}

var (
	reSizePair      = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)\s*/\s*(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)`)
	reSizeSingle    = regexp.MustCompile(`(?i)(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)\b`)
	reUploadSize    = regexp.MustCompile(`(?i)(?:↑|上传|upload)\s*[:：=]?\s*(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)`)
	reDownloadSize  = regexp.MustCompile(`(?i)(?:↓|下载|download)\s*[:：=]?\s*(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)`)
	reTotalSize     = regexp.MustCompile(`(?i)(?:TOT|TOTAL|MAX|总流量|总量|套餐流量|流量总额|配额|quota)\s*[:：=]?\s*(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)`)
	reUsedSize      = regexp.MustCompile(`(?i)(?:USED|已用流量|已使用|流量已用|已用)\s*[:：=]?\s*(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)`)
	reRemainSize    = regexp.MustCompile(`(?i)(?:REMAINING|REMAIN|LEFT|剩余流量|可用流量|剩余)\s*[:：=]?\s*(\d+(?:\.\d+)?)\s*(PB|PiB|TB|TiB|GB|GiB|MB|MiB|KB|KiB|B|P|T|G|M|K)`)
	reExpireDate    = regexp.MustCompile(`(?i)(?:到期时间|套餐到期|过期时间|有效期至|到期|过期|expire[sd]?)\s*[:：=]?\s*(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})`)
	reUserInfoLine  = regexp.MustCompile(`(?i)subscription-userinfo\s*[:=]\s*([^\r\n]+)`)
)

func applyDetectedUsage(view *Subscription, rawText string, nodes []spec.Node) {
	u := detectUsageFromTextAndNodes(rawText, nodes)
	if view.UsedBytes == 0 && u.usedBytes > 0 {
		view.UsedBytes = u.usedBytes
	}
	if view.TotalBytes == 0 && u.totalBytes > 0 {
		view.TotalBytes = u.totalBytes
	}
	if view.RemainingBytes == 0 && u.remainingBytes > 0 {
		view.RemainingBytes = u.remainingBytes
	}
	if view.TotalBytes > 0 && view.UsedBytes == 0 && view.RemainingBytes > 0 && view.TotalBytes >= view.RemainingBytes {
		view.UsedBytes = view.TotalBytes - view.RemainingBytes
	}
	if view.TotalBytes == 0 && view.UsedBytes > 0 && view.RemainingBytes > 0 && view.UsedBytes <= math.MaxInt64-view.RemainingBytes {
		view.TotalBytes = view.UsedBytes + view.RemainingBytes
	}
	if view.ExpiresAt == 0 && u.expiresAt > 0 {
		view.ExpiresAt = u.expiresAt
	}
}

func detectUsageFromTextAndNodes(rawText string, nodes []spec.Node) detectedUsage {
	var u detectedUsage
	if rawText != "" {
		inspectUsageText(&u, rawText)
		if decoded, ok := tryDecodeBase64Text(rawText); ok {
			inspectUsageText(&u, decoded)
		}
	}
	for _, n := range nodes {
		inspectUsageLine(&u, n.Tag)
	}
	finalizeDetectedUsage(&u)
	return u
}

func inspectUsageText(u *detectedUsage, text string) {
	for _, match := range reUserInfoLine.FindAllStringSubmatch(text, 4) {
		parseUserInfoString(u, match[1])
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || len(trimmed) > 512 {
			continue
		}
		if strings.HasPrefix(trimmed, "#") || strings.HasPrefix(strings.ToUpper(trimmed), "STATUS=") || strings.HasPrefix(strings.ToUpper(trimmed), "MAX=") {
			inspectUsageLine(u, trimmed)
		}
	}
}

func inspectUsageLine(u *detectedUsage, line string) {
	if line == "" {
		return
	}
	if m := reUploadSize.FindStringSubmatch(line); len(m) == 3 && u.uploadBytes == 0 {
		u.uploadBytes = parseSizeBytes(m[1], m[2])
	}
	if m := reDownloadSize.FindStringSubmatch(line); len(m) == 3 && u.downloadBytes == 0 {
		u.downloadBytes = parseSizeBytes(m[1], m[2])
	}
	if m := reUsedSize.FindStringSubmatch(line); len(m) == 3 && u.usedBytes == 0 {
		u.usedBytes = parseSizeBytes(m[1], m[2])
	}
	if m := reTotalSize.FindStringSubmatch(line); len(m) == 3 && u.totalBytes == 0 {
		u.totalBytes = parseSizeBytes(m[1], m[2])
	}
	if m := reRemainSize.FindStringSubmatch(line); len(m) == 3 && u.remainingBytes == 0 {
		u.remainingBytes = parseSizeBytes(m[1], m[2])
	}
	inspectPairAndExpiry(u, line)
}

func inspectPairAndExpiry(u *detectedUsage, line string) {
	if m := reSizePair.FindStringSubmatch(line); len(m) == 5 {
		first := parseSizeBytes(m[1], m[2])
		second := parseSizeBytes(m[3], m[4])
		lower := strings.ToLower(line)
		if strings.Contains(lower, "剩余") || strings.Contains(lower, "remain") || strings.Contains(lower, "left") {
			if u.remainingBytes == 0 {
				u.remainingBytes = first
			}
			if u.totalBytes == 0 {
				u.totalBytes = second
			}
		} else {
			if u.usedBytes == 0 {
				u.usedBytes = first
			}
			if u.totalBytes == 0 {
				u.totalBytes = second
			}
		}
	}
	if m := reExpireDate.FindStringSubmatch(line); len(m) == 4 && u.expiresAt == 0 {
		y, _ := strconv.Atoi(m[1])
		mo, _ := strconv.Atoi(m[2])
		d, _ := strconv.Atoi(m[3])
		if y >= 2020 && y <= 2100 && mo >= 1 && mo <= 12 && d >= 1 && d <= 31 {
			u.expiresAt = time.Date(y, time.Month(mo), d, 23, 59, 59, 0, time.Local).UnixMilli()
		}
	}
}

func finalizeDetectedUsage(u *detectedUsage) {
	if u.usedBytes == 0 && (u.uploadBytes > 0 || u.downloadBytes > 0) {
		if u.uploadBytes <= math.MaxInt64-u.downloadBytes {
			u.usedBytes = u.uploadBytes + u.downloadBytes
		}
	}
	if u.totalBytes == 0 && u.usedBytes > 0 && u.remainingBytes > 0 && u.usedBytes <= math.MaxInt64-u.remainingBytes {
		u.totalBytes = u.usedBytes + u.remainingBytes
	}
	if u.usedBytes == 0 && u.totalBytes > 0 && u.remainingBytes > 0 && u.totalBytes >= u.remainingBytes {
		u.usedBytes = u.totalBytes - u.remainingBytes
	}
}

func parseUserInfoString(u *detectedUsage, raw string) {
	values := map[string]int64{}
	for _, field := range strings.Split(raw, ";") {
		key, val, ok := strings.Cut(strings.TrimSpace(field), "=")
		if !ok {
			continue
		}
		n, ok := parseNonNegNumber(strings.TrimSpace(val))
		if ok {
			values[strings.ToLower(strings.TrimSpace(key))] = n
		}
	}
	if values["upload"] > 0 && u.uploadBytes == 0 {
		u.uploadBytes = values["upload"]
	}
	if values["download"] > 0 && u.downloadBytes == 0 {
		u.downloadBytes = values["download"]
	}
	if values["total"] > 0 && u.totalBytes == 0 {
		u.totalBytes = values["total"]
	}
	if values["remaining"] > 0 && u.remainingBytes == 0 {
		u.remainingBytes = values["remaining"]
	}
	if values["expire"] > 0 && values["expire"] <= math.MaxInt64/1000 && u.expiresAt == 0 {
		u.expiresAt = values["expire"] * 1000
	}
}

func parseNonNegNumber(raw string) (int64, bool) {
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n >= 0 {
		return n, true
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > float64(math.MaxInt64/2) {
		return 0, false
	}
	return int64(math.Round(f)), true
}

func parseSizeBytes(numStr, unit string) int64 {
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		return 0
	}
	mult := unitMultiplier(unit)
	if mult == 0 || val > float64(math.MaxInt64/2)/mult {
		return 0
	}
	return int64(math.Round(val * mult))
}

func unitMultiplier(unit string) float64 {
	switch strings.ToUpper(strings.TrimSpace(unit)) {
	case "B":
		return 1
	case "K", "KB", "KIB":
		return 1024
	case "M", "MB", "MIB":
		return 1024 * 1024
	case "G", "GB", "GIB":
		return 1024 * 1024 * 1024
	case "T", "TB", "TIB":
		return 1024 * 1024 * 1024 * 1024
	case "P", "PB", "PIB":
		return 1024 * 1024 * 1024 * 1024 * 1024
	default:
		return 0
	}
}

func tryDecodeBase64Text(text string) (string, bool) {
	compact := strings.TrimRight(strings.Join(strings.Fields(text), ""), "=")
	if compact == "" || strings.Contains(compact, "://") {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.RawStdEncoding} {
		if decoded, err := enc.DecodeString(compact); err == nil && utf8.Valid(decoded) {
			return string(decoded), true
		}
	}
	return "", false
}

func backfillSubUsage(sub *subscription, allNodes []spec.Node) {
	if sub.view.TotalBytes > 0 || sub.view.UsedBytes > 0 || sub.view.RemainingBytes > 0 {
		return
	}
	ownedSet := make(map[string]bool, len(sub.nodeIDs))
	for _, id := range sub.nodeIDs {
		ownedSet[id] = true
	}
	ownedNodes := make([]spec.Node, 0, len(sub.nodeIDs))
	for _, n := range allNodes {
		if ownedSet[n.ID] {
			ownedNodes = append(ownedNodes, n)
		}
	}
	applyDetectedUsage(&sub.view, "", ownedNodes)
}
