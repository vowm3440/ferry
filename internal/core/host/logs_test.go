package host

import (
	"strings"
	"testing"

	"ferry/internal/spec"
	"github.com/sagernet/sing-box/log"
)

func TestSEC4LogRedactionHandlesSlicesAndShortSecrets(t *testing.T) {
	outbound := map[string]any{
		"type":     "wireguard",
		"password": "ab",
		"peers": []any{
			map[string]any{
				"server":         "1.2.3.4",
				"pre_shared_key": "nested-slice-psk-998877",
			},
		},
		"users": []any{
			map[string]any{
				"token": "1",
				"uuid":  "11111111-2222-3333-4444-555555555555",
			},
		},
	}

	buf := newLogBuffer()
	buf.configure("debug", []spec.ParsedNode{{ID: "n1", Tag: "wg", Fields: outbound}})

	// Slice secrets must be redacted.
	buf.WriteMessage(log.LevelInfo, "handshake failed psk=nested-slice-psk-998877 uuid=11111111-2222-3333-4444-555555555555")
	// Short secrets ("ab", "1") must NOT corrupt normal log prose.
	buf.WriteMessage(log.LevelInfo, "table 1 enabled about 12ms latency")
	// Short secrets inside structured sensitive fields MUST still be redacted.
	buf.WriteMessage(log.LevelInfo, `auth failed password="ab" token=1`)

	entries := buf.snapshot(0, 10)
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if strings.Contains(entries[0].Message, "nested-slice-psk-998877") || strings.Contains(entries[0].Message, "11111111-2222-3333-4444-555555555555") {
		t.Fatalf("nested slice secrets leaked in log: %q", entries[0].Message)
	}
	if entries[1].Message != "table 1 enabled about 12ms latency" {
		t.Fatalf("short secrets corrupted normal log text: %q", entries[1].Message)
	}
	if strings.Contains(entries[2].Message, `"ab"`) || strings.Contains(entries[2].Message, "token=1") {
		t.Fatalf("short secrets leaked in structured log fields: %q", entries[2].Message)
	}
}

func TestBridgeLogsUseNodeSecretRedaction(t *testing.T) {
	buf := newLogBuffer()
	pin := strings.Repeat("ab", 32)
	buf.configure("error", []spec.ParsedNode{{Fields: map[string]any{
		"password": "auth-private",
		"obfs":     map[string]any{"password": "obfs-private"},
		"tls":      map[string]any{"pin_sha256": pin},
	}}})
	buf.bridgeReporter("oh-my-hysteria")("auth-private obfs-private "+pin+" "+strings.ToUpper(pin), true)
	entries := buf.snapshot(0, 10)
	if len(entries) != 1 || strings.Contains(entries[0].Message, "private") || strings.Contains(strings.ToLower(entries[0].Message), pin) {
		t.Fatal("bridge log bypassed configured secret redaction")
	}
}

func TestBridgeLogsHideFormattedPins(t *testing.T) {
	buf := newLogBuffer()
	pin := strings.Repeat("ab", 32)
	buf.configure("error", []spec.ParsedNode{{Fields: map[string]any{
		"tls": map[string]any{"pin_sha256": pin},
	}}})
	for _, sep := range []string{"", ":", "-"} {
		formatted := strings.Repeat("aB"+sep, 31) + "aB"
		buf.bridgeReporter("oh-my-hysteria")("pinSHA256="+formatted, false)
	}
	entries := buf.snapshot(0, 10)
	if len(entries) != 3 {
		t.Fatal("missing diagnostics")
	}
	for _, entry := range entries {
		if strings.Contains(entry.Message, "aB") || !strings.Contains(entry.Message, "pinSHA256=") {
			t.Fatal("formatted certificate pin was exposed or diagnostic was lost")
		}
	}
}

func TestBridgeLogsHideShortAuthenticationFields(t *testing.T) {
	buf := newLogBuffer()
	buf.configure("error", []spec.ParsedNode{{Fields: map[string]any{"password": "xz"}}})
	buf.bridgeReporter("oh-my-hysteria")(`auth: xz {"password":"xz", "auth":"xz"} xz.example`, false)
	entries := buf.snapshot(0, 1)
	if len(entries) != 1 || strings.Count(entries[0].Message, "xz") != 1 || !strings.HasSuffix(entries[0].Message, "xz.example") {
		t.Fatal("short auth value exposed or unrelated text damaged")
	}
}

func TestLogRedactorRebuildsConfiguredReplacer(t *testing.T) {
	buf := newLogBuffer()
	buf.configure("debug", []spec.ParsedNode{{Fields: map[string]any{
		"password": "shared-secret",
		"token":    "shared-secret-long",
	}}})
	buf.WriteMessage(log.LevelInfo, "shared-secret-long shared-secret")
	buf.configure("debug", []spec.ParsedNode{{Fields: map[string]any{"password": "fresh-secret"}}})
	buf.WriteMessage(log.LevelInfo, "shared-secret fresh-secret")

	entries := buf.snapshot(0, 10)
	if len(entries) != 2 || strings.Contains(entries[0].Message, "shared-secret") {
		t.Fatal("overlapping configured secrets were not redacted")
	}
	if !strings.Contains(entries[1].Message, "shared-secret") || strings.Contains(entries[1].Message, "fresh-secret") {
		t.Fatal("reconfiguration did not refresh the secret replacer")
	}
}
