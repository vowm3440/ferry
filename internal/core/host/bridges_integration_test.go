//go:build with_clash_api

package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"ferry/internal/core/omhybridge"
	"ferry/internal/core/xraybridge"
	"ferry/internal/spec"
	"ferry/internal/xraypin"
	"github.com/sagernet/sing-box/option"
	"gopkg.in/yaml.v3"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && (os.Args[1] == "run" || os.Args[1] == "client") {
		os.Exit(fakeHostBridge())
	}
	os.Exit(m.Run())
}

func fakeHostBridge() int {
	var addr string
	switch os.Args[1] {
	case "run":
		var cfg struct {
			Inbounds []struct {
				Listen string
				Port   int
			}
		}
		if len(os.Args) != 4 || os.Args[3] != "stdin:" || json.NewDecoder(os.Stdin).Decode(&cfg) != nil || len(cfg.Inbounds) != 1 {
			return 1
		}
		addr = net.JoinHostPort(cfg.Inbounds[0].Listen, strconv.Itoa(cfg.Inbounds[0].Port))
	case "client":
		var cfg struct{ Socks5 struct{ Listen string } }
		data, err := os.ReadFile(os.Args[3])
		if err != nil || yaml.Unmarshal(data, &cfg) != nil {
			return 2
		}
		addr = cfg.Socks5.Listen
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") {
		return 3
	}
	fmt.Fprintln(os.Stdout, "presto: stdout-private")
	fmt.Fprintln(os.Stderr, "x509: certificate signed by unknown authority raw-secret user:pw@hidden.example")
	l, err := net.Listen("tcp4", addr)
	if err != nil {
		return 4
	}
	defer l.Close()
	time.Sleep(20 * time.Second)
	return 0
}

func fakeHostSpec(t *testing.T) (spec.RunSpec, string) {
	t.Helper()
	base := t.TempDir()
	for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(key, base)
	}
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := xraypin.InspectBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	s := dualBridgeSpec()
	s.Inbound.MixedPort = hostFixture(t, 1080).Inbound.MixedPort
	s.XrayBridge = spec.XrayBridgeConfig{Enabled: true, BinaryPath: path, SHA256: info.SHA256}
	s.OMHYBridge = s.XrayBridge
	return s, base
}

func checkHostTempClean(t *testing.T, base string) {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(base, "ferry-omhy*", "omhy-*"))
	if err != nil || len(dirs) != 0 {
		t.Fatal("OMHY run survived shutdown")
	}
}

func TestHostDualBridgeStartStop(t *testing.T) {
	s, base := fakeHostSpec(t)
	h := New()
	if err := h.Start(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	defer h.Stop(t.Context())
	running := h.current
	if running == nil || running.xrayBridge == nil || running.omhyBridge == nil {
		t.Fatal("missing bridge ownership")
	}
	if err := h.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-running.xrayBridge.Done():
	default:
		t.Fatal("Xray leaked")
	}
	checkHostTempClean(t, base)
	for _, entry := range h.logs.snapshot(0, 100) {
		if strings.Contains(entry.Message, "辅核意外退出") {
			t.Fatal("normal shutdown reported as crash")
		}
	}
}

func TestBridgeLogsAndUnexpectedExitSurviveStartupContext(t *testing.T) {
	s, _ := fakeHostSpec(t)
	h := New()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := h.Start(ctx, s); err != nil {
		t.Fatal(err)
	}
	defer h.Stop(t.Context())
	cancel()
	waitBridgeLogs(t, h, "证书")
	if err := errors.Join(h.current.xrayBridge.Close(), h.current.omhyBridge.Close()); err != nil {
		t.Fatal(err)
	}
	waitBridgeLogs(t, h, "辅核意外退出")
}

func TestBridgeRuntimeLogRedactsLocalCredentialsAndExecutablePins(t *testing.T) {
	s, _ := fakeHostSpec(t)
	h := New()
	cfg, group, err := h.prepareOptions(t.Context(), s, bridgeStarters{xray: xraybridge.Start, omhy: omhybridge.Start})
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()
	secrets := []string{s.XrayBridge.SHA256, strings.ToUpper(s.OMHYBridge.SHA256)}
	for _, out := range cfg.options.Outbounds {
		if ep, ok := out.Options.(*option.SOCKSOutboundOptions); ok {
			secrets = append(secrets, ep.Username, ep.Password)
		}
	}
	if len(secrets) != 6 {
		t.Fatal("expected two authenticated loopback endpoints")
	}
	inst, err := newInstance(&cfg, s, h.logs, "")
	if err != nil {
		t.Fatal(err)
	}
	defer inst.close()
	if len(cfg.options.Outbounds) != 0 {
		t.Fatal("expected newInstance to release cfg.options after box.New")
	}
	h.logs.bridgeReporter("Xray")("diagnostic "+strings.Join(secrets, " "), false)
	for _, entry := range h.logs.snapshot(0, 100) {
		if !strings.Contains(entry.Message, "diagnostic") {
			continue
		}
		for _, secret := range secrets {
			if strings.Contains(entry.Message, secret) {
				t.Fatal("host redaction omitted a generated credential or executable pin")
			}
		}
		return
	}
	t.Fatal("missing diagnostic")
}

func waitBridgeLogs(t *testing.T, h *Host, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var xray, omhy bool
		for _, entry := range h.logs.snapshot(0, 100) {
			if strings.Contains(entry.Message, "raw-secret") || strings.Contains(entry.Message, "hidden.example") || strings.Contains(entry.Message, "Presto") {
				t.Fatal("untrusted bridge output or stdout reached logs")
			}
			if entry.Level == "error" && strings.Contains(entry.Message, want) {
				xray = xray || strings.Contains(entry.Message, "Xray")
				omhy = omhy || strings.Contains(entry.Message, "oh-my-hysteria")
			}
		}
		if xray && omhy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing %q diagnostics: Xray=%v, OMHY=%v", want, xray, omhy)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBridgeMapAndRollback(t *testing.T) {
	s, base := fakeHostSpec(t)
	h := New()
	cfg, group, err := h.prepareOptions(t.Context(), s, bridgeStarters{xray: xraybridge.Start, omhy: omhybridge.Start})
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()
	seen := map[uint16]bool{}
	for i, node := range s.Nodes {
		ob := cfg.options.Outbounds[i]
		ep, ok := ob.Options.(*option.SOCKSOutboundOptions)
		if !ok || ob.Tag != node.ID || ep.Server != "127.0.0.1" || ep.Username == "" || ep.Password == "" || seen[ep.ServerPort] {
			t.Fatal("invalid combined endpoints")
		}
		seen[ep.ServerPort] = true
	}
	if err := group.Close(); err != nil {
		t.Fatal(err)
	}
	checkHostTempClean(t, base)
	var started *xraybridge.Process
	ready := make(chan struct{})
	starters := bridgeStarters{xray: func(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.ParsedNode, service bool) (*xraybridge.Process, map[string]xraybridge.Endpoint, error) {
		p, m, err := xraybridge.Start(ctx, cfg, nodes, service)
		started = p
		close(ready)
		return p, m, err
	}, omhy: func(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.ParsedNode, service bool) (*omhybridge.Process, map[string]omhybridge.Endpoint, error) {
		<-ready
		return omhybridge.Start(ctx, cfg, nodes, service)
	}}
	s.OMHYBridge.SHA256 = strings.Repeat("a", 64)
	if _, group, err = h.prepareOptions(t.Context(), s, starters); err == nil || !strings.Contains(err.Error(), "SHA-256") || group != nil || started == nil {
		t.Fatalf("expected failure after Xray startup, got %v", err)
	}
	select {
	case <-started.Done():
	default:
		t.Fatal("Xray leaked on OMHY failure")
	}
	checkHostTempClean(t, base)
}

func TestTunBypassUsesActualLaunchedImages(t *testing.T) {
	s, base := fakeHostSpec(t)
	verified := s.OMHYBridge
	s.Inbound.Tun.Enabled = true
	s.XrayBridge.BinaryPath = filepath.Join(base, "alias-xray.exe")
	s.OMHYBridge.BinaryPath = filepath.Join(base, "alias-omhy.exe")
	digest := s.StartupDigest()
	starters := bridgeStarters{xray: func(ctx context.Context, _ spec.XrayBridgeConfig, nodes []spec.ParsedNode, service bool) (*xraybridge.Process, map[string]xraybridge.Endpoint, error) {
		return xraybridge.Start(ctx, verified, nodes, service)
	}, omhy: func(ctx context.Context, _ spec.XrayBridgeConfig, nodes []spec.ParsedNode, service bool) (*omhybridge.Process, map[string]omhybridge.Endpoint, error) {
		return omhybridge.Start(ctx, verified, nodes, service)
	}}
	cfg, group, err := New().prepareOptions(t.Context(), s, starters)
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()
	path, err := filepath.EvalSymlinks(verified.BinaryPath)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	for _, r := range cfg.options.Route.Rules {
		for _, pattern := range r.DefaultOptions.ProcessPathRegex {
			count++
			if !regexp.MustCompile(pattern).MatchString(path) {
				t.Errorf("bypass does not match verified image %q", pattern)
			}
		}
	}
	if count != 2 || s.StartupDigest() != digest {
		t.Fatalf("bypass count %d or digest changed", count)
	}
}

func TestHostRejectsBridgeExitDuringHandoff(t *testing.T) {
	for _, early := range []string{"xray", "omhy"} {
		t.Run(early, func(t *testing.T) {
			s, base := fakeHostSpec(t)
			ready := make(chan struct{})
			var x *xraybridge.Process
			starters := bridgeStarters{xray: func(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.ParsedNode, service bool) (*xraybridge.Process, map[string]xraybridge.Endpoint, error) {
				if early == "omhy" {
					<-ready
				}
				p, eps, err := xraybridge.Start(ctx, cfg, nodes, service)
				x = p
				if early == "xray" {
					p.Close()
					close(ready)
				}
				return p, eps, err
			}, omhy: func(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.ParsedNode, service bool) (*omhybridge.Process, map[string]omhybridge.Endpoint, error) {
				if early == "xray" {
					<-ready
				}
				p, eps, err := omhybridge.Start(ctx, cfg, nodes, service)
				if early == "omhy" {
					p.Close()
					close(ready)
				}
				return p, eps, err
			}}
			_, group, err := New().prepareOptions(t.Context(), s, starters)
			defer group.Close()
			if err == nil || !strings.Contains(err.Error(), "退出") || !strings.Contains(err.Error(), "证书") || group != nil || x == nil {
				t.Fatalf("published a dead bridge or failed before handoff: %v", err)
			}
			select {
			case <-x.Done():
			default:
				t.Fatal("Xray survived failed handoff")
			}
			checkHostTempClean(t, base)
		})
	}
}

func TestHostReleasesBridgesOnCoreStartFailure(t *testing.T) {
	s, base := fakeHostSpec(t)
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	s.Inbound.MixedPort = uint16(busy.Addr().(*net.TCPAddr).Port)
	h := New()
	defer h.Stop(t.Context())
	err = h.Start(t.Context(), s)
	if err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "内核启动失败") {
		t.Fatalf("expected occupied port, got %v", err)
	}
	checkHostTempClean(t, base)
}
