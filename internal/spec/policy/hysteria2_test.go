package policy

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"testing"
)

func TestHysteria2Policy(t *testing.T) {
	base := map[string]any{"password": "secret", "tls": map[string]any{"enabled": true}}
	check := func(key string, value any, valid bool) {
		t.Helper()
		raw := mutatedOutbound(t, "hysteria2", base, key, value)
		if valid {
			assertOutboundPreserved(t, raw)
		} else {
			assertOutboundRejected(t, raw)
		}
	}
	for _, cfg := range []map[string]any{
		{"type": "gecko", "password": "x"},
		{"type": "gecko", "password": strings.Repeat("p", 8192), "min_packet_size": 64, "max_packet_size": 2048},
		{"type": "gecko", "password": "x", "min_packet_size": 900, "max_packet_size": 900},
		{"type": "gecko", "password": "x", "max_packet_size": 1024},
	} {
		check("obfs", cfg, true)
	}
	for _, cfg := range []map[string]any{
		{"type": "gecko"}, {"type": "gecko", "password": ""}, {"type": "gecko", "password": strings.Repeat("p", 8193)},
		{"type": "gecko", "password": "x", "min_packet_size": 1001, "max_packet_size": 1000},
		{"type": "gecko", "password": "x", "extra": true}, {"type": "salamander", "password": "x", "min_packet_size": 512},
	} {
		check("obfs", cfg, false)
	}
	for _, key := range []string{"min_packet_size", "max_packet_size"} {
		for _, v := range []any{63, 2049, 512.5, "512", false, nil} {
			check("obfs", map[string]any{"type": "gecko", "password": "x", key: v}, false)
		}
	}
	for _, key := range []string{"disable_path_mtu_discovery", "disable_chrome_parrot"} {
		check(key, true, true)
		check(key, false, true)
		for _, v := range []any{json.RawMessage("null"), 1, "true"} {
			check(key, v, false)
		}
	}
	base["hop_interval"] = "1m"
	check("hop_interval_max", "1m0s", true)
	check("hop_interval_max", "59s", false)
	check("hop_interval_max", "24h1s", false)
	check("hop_interval_max", "1m1s", true)
}

func TestHysteria2PolicyPortBounds(t *testing.T) {
	base := map[string]any{"password": "secret", "tls": map[string]any{"enabled": true}}
	var many []string
	for i := 1; i <= 33; i++ {
		many = append(many, fmt.Sprintf("%d:%d", i, i))
	}
	for _, ports := range [][]string{{"1:32768"}, {"20000:50000", "443:443", "65535:65535"}, many[:32]} {
		assertOutboundPreserved(t, mutatedOutbound(t, "hysteria2", base, "server_ports", ports))
	}
	for _, ports := range [][]string{{}, {"0:1"}, {"1:65536"}, {"3:2"}, {"1-2"}, {"443"}, {"+1:2"}, {"1:32769"}, {"1:32768", "65535:65535"}, {"1:2", "2:5"}, {"6:9", "1:7"}, {"443:443", "443:443"}, many} {
		t.Run(fmt.Sprint(ports), func(t *testing.T) {
			assertOutboundRejected(t, mutatedOutbound(t, "hysteria2", base, "server_ports", ports))
		})
	}
}

func TestECHPublicNameAndExtensions(t *testing.T) {
	data, _ := base64.StdEncoding.DecodeString(echSample)
	for _, name := range []string{"cloudflare-ech-com", "cloudflare-ech.co.", "1234:1234:1234::12"} {
		b := bytes.Clone(data)
		if len(name) != 18 {
			t.Fatal("wrong test name length")
		}
		copy(b[51:], name)
		if _, ok := ParseECHConfigList(base64.StdEncoding.EncodeToString(b)); ok {
			t.Errorf("invalid ECH public_name %q", name)
		}
	}
	for _, tc := range []struct {
		ext   []byte
		valid bool
	}{
		{[]byte{0, 1, 0, 1, 42}, true}, {[]byte{0, 1, 0, 2, 42}, false}, {[]byte{0, 1, 0, 0, 0, 1, 0, 0}, false},
	} {
		b := append(bytes.Clone(data), tc.ext...)
		for _, offset := range []int{1, 5, 70} {
			b[offset] += byte(len(tc.ext))
		}
		if _, ok := ParseECHConfigList(base64.StdEncoding.EncodeToString(b)); ok != tc.valid {
			t.Errorf("extension %x valid=%v", tc.ext, ok)
		}
	}
}

// Valid X25519 ECHConfigList from Go's crypto/tls TestDecodeECHConfigLists.
const echSample = "AEX+DQBBWQAgACCSoBIz2yIYUYzLu7wk3yBoavQXs3OI3mRg6UARl0d3CQAEAAEAAQASY2xvdWRmbGFyZS1lY2guY29tAAA="

func TestECHInlinePolicy(t *testing.T) {
	data, _ := base64.StdEncoding.DecodeString(echSample)
	block := strings.TrimSpace(string(pem.EncodeToMemory(&pem.Block{Type: "ECH CONFIGS", Bytes: data})))
	outbound := func(ech any) string {
		return mutatedOutbound(t, "hysteria2", map[string]any{"password": "secret"}, "tls", map[string]any{"enabled": true, "ech": ech})
	}
	for _, cfg := range []any{echSample, []string{echSample}, []string{block}, strings.Split(block, "\n")} {
		clean, err := SanitizeOutbound([]byte(outbound(map[string]any{"enabled": true, "config": cfg})))
		if err != nil {
			t.Errorf("valid inline ECH rejected: %v", err)
			continue
		}
		var o struct {
			TLS struct{ ECH struct{ Config []string } }
		}
		if json.Unmarshal(clean, &o) != nil || len(o.TLS.ECH.Config) != 1 || o.TLS.ECH.Config[0] != block {
			t.Error("not a single native PEM block")
		}
	}
	assertOutboundPreserved(t, outbound(map[string]any{"enabled": true}))
	for _, bad := range []any{[]string{}, []string{""}, []string{"/tmp/config.pem"}, []string{"not ECH"}, []string{block, block}, []string{"junk\n" + block}, []string{block + "\ntrailing"}, []string{strings.ReplaceAll(block, "ECH CONFIGS", "PUBLIC KEY")}, []any{1}, nil} {
		t.Run(fmt.Sprintf("bad_%T", bad), func(t *testing.T) {
			assertOutboundRejected(t, outbound(map[string]any{"enabled": true, "config": bad}))
		})
	}
	for _, k := range []string{"config_path", "pq_signature_schemes_enabled", "dynamic_record_sizing_disabled"} {
		assertOutboundRejected(t, outbound(map[string]any{"enabled": true, k: true}))
	}
}

func TestECHRejectsBrokenFrames(t *testing.T) {
	data, _ := base64.StdEncoding.DecodeString(echSample)
	validate := func(b []byte) bool {
		return validECH(map[string]any{"enabled": true, "config": []any{base64.StdEncoding.EncodeToString(b)}})
	}
	two := append(bytes.Clone(data), data[2:]...)
	two[1] = 138
	if !validate(two) {
		t.Fatal("two complete configs rejected")
	}
	for _, i := range []int{1, 2, 3, 5, 10, 44, 50, 70, 72, len(two) - 1} {
		b := bytes.Clone(two)
		b[i] ^= 1
		if validate(b) {
			t.Errorf("accepted corrupt byte %d", i)
		}
	}
	for _, b := range [][]byte{{0, 0}, {0, 3, 0xfe, 0x0d, 0}, {0, 4, 0xfe, 0x0d, 0, 0}, {0, 5, 0xfe, 0x0d, 0, 1, 0}, data[:len(data)-1], append(bytes.Clone(data), 0)} {
		if validate(b) {
			t.Errorf("accepted malformed %x", b)
		}
	}
}
