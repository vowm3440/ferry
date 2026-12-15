//go:build with_quic

package compile

import (
	"encoding/base64"
	"encoding/pem"
	"net/url"
	"slices"
	"testing"
	"time"

	"ferry/internal/convert"
	"ferry/internal/spec"
	"github.com/sagernet/sing-box/option"
)

func TestHysteria2FixedPortWithHoppingAndQUICFlags(t *testing.T) {
	link := "hy2://pw@hy.example.org:57043?mport=50000-60000&sni=hy.example.org&alpn=h3&disable-path-mtu-discovery=1&disable_chrome_parrot=true"
	result, err := convert.ParseText(link)
	if err != nil || len(result.Nodes) != 1 || len(result.Skipped) != 0 {
		t.Fatalf("import error: %v, skips: %+v", err, result.Skipped)
	}
	s := spec.Default()
	s.Nodes = result.Nodes
	opts := checkNoDeprecations(t, s, nil)
	hy, ok := opts.Outbounds[0].Options.(*option.Hysteria2OutboundOptions)
	if !ok || hy.Server != "hy.example.org" || hy.ServerPort != 57043 || !slices.Equal(hy.ServerPorts, []string{"50000:60000"}) {
		t.Fatal("native authority and hopping ports must both be preserved")
	}
	if hy.TLS == nil || !hy.TLS.Enabled || hy.TLS.ServerName != hy.Server || !slices.Equal(hy.TLS.ALPN, []string{"h3"}) {
		t.Fatal("missing TLS server name or h3 ALPN")
	}
	if !hy.DisablePathMTUDiscovery || !hy.DisableChromeParrot {
		t.Fatal("native QUIC flags lost")
	}
}

func TestHysteria2GeckoECHCompileAndNewWithoutDeprecations(t *testing.T) {
	const ech = "AEX+DQBBWQAgACCSoBIz2yIYUYzLu7wk3yBoavQXs3OI3mRg6UARl0d3CQAEAAEAAQASY2xvdWRmbGFyZS1lY2guY29tAAA="
	link := "hy2://user:pass@hy.example.org:20000-30000,443?sni=hy.example.org&alpn=h3&obfs=gecko&obfs-password=example" +
		"&gecko-min-packet-size=512&gecko-max-packet-size=1400&up=50&down=1G&hop_interval=30&hop_interval_max=1m" +
		"&bbr_profile=conservative&disable_chrome_parrot=true&ech=" + url.QueryEscape(ech) + "#Gecko"
	result, err := convert.ParseText(link)
	if err != nil || len(result.Nodes) != 1 || len(result.Skipped) != 0 {
		t.Fatalf("import error: %v, skips: %+v", err, result.Skipped)
	}
	s := spec.Default()
	s.Nodes = result.Nodes
	opts := checkNoDeprecations(t, s, nil)
	hy, ok := opts.Outbounds[0].Options.(*option.Hysteria2OutboundOptions)
	if !ok || hy.Server != "hy.example.org" || hy.Password != "user:pass" || hy.ServerPort != 0 || !slices.Equal(hy.ServerPorts, []string{"20000:30000", "443:443"}) {
		t.Fatal("wrong native Hysteria2 authority")
	}
	if hy.Obfs == nil || hy.Obfs.Type != "gecko" || hy.Obfs.Password != "example" || hy.Obfs.GeckoOptions.MinPacketSize != 512 || hy.Obfs.GeckoOptions.MaxPacketSize != 1400 {
		t.Fatal("Gecko options lost")
	}
	if time.Duration(hy.HopInterval) != 30*time.Second || time.Duration(hy.HopIntervalMax) != time.Minute || hy.UpMbps != 50 || hy.DownMbps != 1000 || hy.BBRProfile != "conservative" || !hy.DisableChromeParrot {
		t.Fatal("hop, BBR or bandwidth options lost")
	}
	if hy.TLS == nil || hy.TLS.ServerName != "hy.example.org" || !slices.Equal(hy.TLS.ALPN, []string{"h3"}) || hy.TLS.ECH == nil || !hy.TLS.ECH.Enabled || hy.TLS.ECH.ConfigPath != "" || len(hy.TLS.ECH.Config) != 1 {
		t.Fatal("missing inline ECH or ALPN")
	}
	block, rest := pem.Decode([]byte(hy.TLS.ECH.Config[0]))
	if block == nil || len(rest) != 0 || block.Type != "ECH CONFIGS" || base64.StdEncoding.EncodeToString(block.Bytes) != ech {
		t.Fatal("invalid native ECH config")
	}
}

func TestHysteria2OneSidedNativeBounds(t *testing.T) {
	for _, tc := range []struct {
		query    string
		lo, hi   int
		interval time.Duration
	}{
		{"gecko-min-packet-size=1400", 1400, 1400, 0},
		{"gecko-max-packet-size=256", 256, 256, 0},
		{"gecko-min-packet-size=512", 512, 0, 0},
		{"hop_interval_max=60s", 0, 0, 30 * time.Second},
		{"hop_interval_max=10s", 0, 0, 10 * time.Second},
	} {
		t.Run(tc.query, func(t *testing.T) {
			result, err := convert.ParseText("hy2://pw@hy.example.org:3000-3010?obfs=gecko&obfs-password=example&" + tc.query)
			if err != nil || len(result.Nodes) != 1 {
				t.Fatalf("import: %v, skips %+v", err, result.Skipped)
			}
			s := spec.Default()
			s.Nodes = result.Nodes
			opts := checkNoDeprecations(t, s, nil)
			hy := opts.Outbounds[0].Options.(*option.Hysteria2OutboundOptions)
			if hy.Obfs == nil || hy.Obfs.GeckoOptions.MinPacketSize != tc.lo || hy.Obfs.GeckoOptions.MaxPacketSize != tc.hi || time.Duration(hy.HopInterval) != tc.interval {
				t.Fatalf("invalid defaults for %s", tc.query)
			}
		})
	}
}
