package host

import (
	"encoding/json"
	"strings"
	"testing"

	"ferry/internal/spec"
	"github.com/sagernet/sing-box/log"
)

func TestSEC4LogRedactionHandlesSlicesAndShortSecrets(t *testing.T) {
	s := spec.Default()
	s.Log.Level = "debug"
	outbound, _ := json.Marshal(map[string]any{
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
	})
	s.Nodes = []spec.Node{{ID: "n1", Tag: "wg", Outbound: outbound}}

	buf := newLogBuffer()
	buf.configure(s)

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
