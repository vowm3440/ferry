package host

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/log"
)

const minGlobalSecretLen = 4

var (
	logURL                 = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s]+`)
	logSHA256              = regexp.MustCompile(`(?i)[0-9a-f]{2}(?:[:-]?[0-9a-f]{2}){31}`)
	structuredSecretRegexp = regexp.MustCompile(`(?i)\b(password|uuid|private_key|pre_shared_key|preshared_key|auth|auth_str|token)\b(["']?\s*[:=]\s*)(?:"([^"\r\n]*)"|'([^'\r\n]*)'|([^\s,;}\]]+))`)
)

type logBuffer struct {
	redaction atomic.Pointer[logRedactor]
	mu        sync.Mutex
	source    string
	entries   []telemetry.LogEntry
	start     int
	seq       int64
}

type logRedactor struct {
	secretReplacer *strings.Replacer
	secrets        []string
	shortSecrets   map[string]bool
	level          log.Level
}

func newLogBuffer() *logBuffer {
	b := &logBuffer{source: rand.Text()}
	b.redaction.Store(&logRedactor{level: log.LevelInfo})
	return b
}

func (b *logBuffer) configure(levelName string, nodes []spec.ParsedNode, bridgeSecrets ...string) {
	level, levelErr := log.ParseLevel(levelName)
	next := &logRedactor{level: level}
	seen := make(map[string]bool)
	for _, secret := range bridgeSecrets {
		next.recordSecret(secret, seen)
	}
	for _, node := range nodes {
		next.collectSecretsValue(node.Fields, seen)
	}
	sort.Slice(next.secrets, func(i, j int) bool { return len(next.secrets[i]) > len(next.secrets[j]) })
	replacements := make([]string, 0, len(next.secrets)*2)
	for _, secret := range next.secrets {
		replacements = append(replacements, secret, "[凭据已隐藏]")
	}
	if len(next.secrets) > 0 {
		next.secretReplacer = strings.NewReplacer(replacements...)
		next.secretReplacer.Replace("") // Build the immutable trie before publication.
	}
	b.mu.Lock()
	if levelErr != nil {
		next.level = b.redaction.Load().level
	}
	b.redaction.Store(next)
	b.mu.Unlock()
}

func (b *logRedactor) collectSecretsValue(v any, seen map[string]bool) {
	switch typed := v.(type) {
	case map[string]any:
		for key, value := range typed {
			if isSecretField(key) {
				if secret, ok := value.(string); ok {
					b.recordSecret(secret, seen)
					if key == "pin_sha256" {
						b.recordSecret(strings.ToUpper(secret), seen)
					}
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
	case "password", "uuid", "private_key", "pre_shared_key", "preshared_key", "auth_str", "token", "pin_sha256":
		return true
	}
	return false
}

func (b *logRedactor) recordSecret(secret string, seen map[string]bool) {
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

func (b *logRedactor) redactMessage(message string) string {
	if len(message) < 64 && b.secretReplacer == nil && len(b.shortSecrets) == 0 && !strings.Contains(message, "://") {
		return message
	}
	if strings.Contains(message, "://") {
		message = logURL.ReplaceAllString(message, "[地址已隐藏]")
	}
	if b.secretReplacer != nil {
		message = b.secretReplacer.Replace(message)
	}
	// A certificate or executable fingerprint may be printed in another
	// case or with separators after validation normalized its stored value.
	if len(message) >= 64 {
		message = logSHA256.ReplaceAllString(message, "[凭据已隐藏]")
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

func (b *logBuffer) bridgeReporter(name string) func(string, bool) {
	return func(detail string, exited bool) {
		message := name + " 辅核"
		if exited {
			message += "意外退出，相关节点将暂时无法连接，请检查日志或重启内核"
		}
		if detail != "" {
			message += "：" + detail
		}
		b.WriteMessage(log.LevelError, message)
	}
}

func (b *logBuffer) WriteMessage(level log.Level, message string) {
	for {
		snapshot := b.redaction.Load()
		if level > snapshot.level {
			return
		}
		redacted := snapshot.redactMessage(message)
		if len(redacted) > 1024 {
			redacted = redacted[:1024]
			for !utf8.ValidString(redacted) {
				redacted = redacted[:len(redacted)-1]
			}
		}
		if b.commitMessage(snapshot, level, redacted) {
			return
		}
	}
}

func (b *logBuffer) commitMessage(snapshot *logRedactor, level log.Level, message string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.redaction.Load() != snapshot {
		return false
	}
	b.seq++
	entry := telemetry.LogEntry{Seq: b.seq, Time: time.Now().UnixMilli(), Level: log.FormatLevel(level), Message: message}
	if len(b.entries) < telemetry.LogCapacity {
		b.entries = append(b.entries, entry)
	} else {
		b.entries[b.start] = entry
		b.start = (b.start + 1) % telemetry.LogCapacity
	}
	return true
}

func (b *logBuffer) setLevel(level log.Level) {
	b.mu.Lock()
	defer b.mu.Unlock()
	next := *b.redaction.Load()
	next.level = level
	b.redaction.Store(&next)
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
	start := max(q.After-p.Oldest+1, 0)
	count := max(int64(len(b.entries))-start, 0)
	count = min(count, max(p.High-p.Oldest-start+1, 0))
	count = min(count, int64(q.Limit))
	p.Entries = make([]telemetry.LogEntry, 0, int(count))
	for i := start; i < start+count; i++ {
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
	return h.operate(ctx, func() error {
		i := h.active()
		if i == nil {
			return errStopped
		}
		i.box.LogFactory().SetLevel(parsed)
		h.logs.setLevel(parsed)
		h.mu.Lock()
		h.state.LogLevel = level
		h.mu.Unlock()
		return nil
	})
}
