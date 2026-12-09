package host

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/log"
)

const minGlobalSecretLen = 4

var (
	logURL                 = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s]+`)
	structuredSecretRegexp = regexp.MustCompile(`(?i)\b(password|uuid|private_key|pre_shared_key|preshared_key|auth_str|token)\b(\s*[:=]\s*)(?:"([^"\r\n]*)"|'([^'\r\n]*)'|([^\s,;}\]]+))`)
)

type logBuffer struct {
	mu           sync.Mutex
	source       string
	entries      []telemetry.LogEntry
	start        int
	seq          int64
	secrets      []string
	shortSecrets map[string]bool
	level        log.Level
}

func newLogBuffer() *logBuffer { return &logBuffer{level: log.LevelInfo, source: rand.Text()} }

func (b *logBuffer) configure(s spec.RunSpec) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.secrets = nil
	b.shortSecrets = nil
	if level, err := log.ParseLevel(s.Log.Level); err == nil {
		b.level = level
	}
	seen := make(map[string]bool)
	for _, node := range s.Nodes {
		var data map[string]any
		if json.Unmarshal(node.Outbound, &data) == nil {
			b.collectSecretsValue(data, seen)
		}
	}
	sort.Slice(b.secrets, func(i, j int) bool { return len(b.secrets[i]) > len(b.secrets[j]) })
}

func (b *logBuffer) collectSecretsValue(v any, seen map[string]bool) {
	switch typed := v.(type) {
	case map[string]any:
		for key, value := range typed {
			if isSecretField(key) {
				if secret, ok := value.(string); ok {
					b.recordSecret(secret, seen)
					continue
				}
			}
			b.collectSecretsValue(value, seen)
		}
	case []any:
		for _, item := range typed {
			b.collectSecretsValue(item, seen)
		}
	}
}

func isSecretField(key string) bool {
	switch key {
	case "password", "uuid", "private_key", "pre_shared_key", "preshared_key", "auth_str", "token":
		return true
	}
	return false
}

func (b *logBuffer) recordSecret(secret string, seen map[string]bool) {
	if secret == "" || seen[secret] {
		return
	}
	seen[secret] = true
	if len(secret) < minGlobalSecretLen {
		if b.shortSecrets == nil {
			b.shortSecrets = make(map[string]bool)
		}
		b.shortSecrets[secret] = true
		return
	}
	b.secrets = append(b.secrets, secret)
}

func (b *logBuffer) redactMessage(message string) string {
	message = logURL.ReplaceAllString(message, "[地址已隐藏]")
	for _, secret := range b.secrets {
		message = strings.ReplaceAll(message, secret, "[凭据已隐藏]")
	}
	if len(b.shortSecrets) > 0 {
		message = structuredSecretRegexp.ReplaceAllStringFunc(message, func(match string) string {
			sub := structuredSecretRegexp.FindStringSubmatch(match)
			val := sub[3] + sub[4] + sub[5]
			if !b.shortSecrets[val] {
				return match
			}
			return sub[1] + sub[2] + "[凭据已隐藏]"
		})
	}
	return message
}

func (b *logBuffer) WriteMessage(level log.Level, message string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if level > b.level {
		return
	}
	message = b.redactMessage(message)
	if len(message) > 1024 {
		message = message[:1024]
		for !utf8.ValidString(message) {
			message = message[:len(message)-1]
		}
	}
	b.seq++
	entry := telemetry.LogEntry{Seq: b.seq, Time: time.Now().UnixMilli(), Level: log.FormatLevel(level), Message: message}
	if len(b.entries) < telemetry.LogCapacity {
		b.entries = append(b.entries, entry)
	} else {
		b.entries[b.start] = entry
		b.start = (b.start + 1) % telemetry.LogCapacity
	}
}

func (b *logBuffer) snapshot(after int64, limit int) []telemetry.LogEntry {
	page, _ := b.page(telemetry.LogPageRequest{After: after, Limit: min(max(limit, 1), telemetry.LogPageSize)})
	return page.Entries
}

func (b *logBuffer) page(q telemetry.LogPageRequest) (telemetry.LogPage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if q.After < 0 || q.Through < 0 || q.Limit < 1 || q.Limit > telemetry.LogPageSize {
		return telemetry.LogPage{}, errors.New("日志查询范围无效")
	}
	p := telemetry.LogPage{Source: b.source, Oldest: b.seq - int64(len(b.entries)) + 1, High: b.seq, Entries: []telemetry.LogEntry{}}
	if q.Through != 0 {
		if q.Source != b.source || q.Through > b.seq {
			return telemetry.LogPage{}, errors.New("日志来源已更换，请重新读取")
		}
		p.High = q.Through
	} else if q.Source != "" && q.Source != b.source {
		q.After = 0
	}
	for i := max(q.After-p.Oldest+1, 0); i < int64(len(b.entries)) && p.Oldest+i <= p.High && len(p.Entries) < q.Limit; i++ {
		p.Entries = append(p.Entries, b.entries[(b.start+int(i))%len(b.entries)])
	}
	return p, nil
}

func (h *Host) LogPage(ctx context.Context, q telemetry.LogPageRequest) (telemetry.LogPage, error) {
	if ctx.Err() != nil {
		return telemetry.LogPage{}, errCanceled
	}
	return h.logs.page(q)
}

func (h *Host) Logs(ctx context.Context, after int64, limit int) ([]telemetry.LogEntry, error) {
	if ctx.Err() != nil {
		return nil, errCanceled
	}
	if after < 0 || limit < 1 || limit > 200 {
		return nil, errors.New("日志查询范围无效")
	}
	return h.logs.snapshot(after, limit), nil
}

func (h *Host) SetLogLevel(ctx context.Context, level string) error {
	parsed, err := log.ParseLevel(level)
	if err != nil {
		return errors.New("日志级别无效")
	}
	if ctx.Err() != nil {
		return errCanceled
	}
	i := h.active()
	if i == nil {
		return errStopped
	}
	i.box.LogFactory().SetLevel(parsed)
	h.logs.mu.Lock()
	h.logs.level = parsed
	h.logs.mu.Unlock()
	return nil
}
