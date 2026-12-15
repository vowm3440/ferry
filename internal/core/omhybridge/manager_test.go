package omhybridge

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ferry/internal/core/compile"
	"ferry/internal/spec"
	"ferry/internal/xraypin"
	"gopkg.in/yaml.v3"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "client" {
		os.Exit(fakeClient())
	}
	os.Exit(m.Run())
}

func fakeClient() int {
	if len(os.Args) != 6 || os.Args[2] != "-c" || os.Args[4] != "-l" || os.Args[5] != "error" || os.Getenv("GOMEMLIMIT") != "64MiB" || os.Getenv("GOGC") != "50" {
		return 1
	}
	for _, s := range os.Environ() {
		key, _, _ := strings.Cut(s, "=")
		if key != "GOMEMLIMIT" && key != "GOGC" && !strings.EqualFold(key, "SystemRoot") {
			return 2
		}
	}
	path := os.Args[3]
	raw, err := os.ReadFile(path)
	var cfg struct {
		Auth   string
		Lazy   bool
		Socks5 struct {
			Listen, Username, Password string
			DisableUDP                 *bool `yaml:"disableUDP"`
		}
	}
	if err != nil || yaml.Unmarshal(raw, &cfg) != nil || !cfg.Lazy || !strings.HasPrefix(cfg.Socks5.Listen, "127.0.0.1:") || len(cfg.Socks5.Username) != 24 || len(cfg.Socks5.Password) != 24 || cfg.Socks5.DisableUDP == nil || *cfg.Socks5.DisableUDP {
		return 3
	}
	switch cfg.Auth {
	case "restricted":
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			f.Close()
			return 4
		} else if !errors.Is(err, os.ErrPermission) {
			return 5
		}
		if f, err := os.CreateTemp(filepath.Dir(path), "child"); err == nil {
			f.Close()
			return 6
		}
	case "exit-secret":
		fmt.Fprintln(os.Stderr, string(raw))
		return 7
	case "stall":
		time.Sleep(20 * time.Second)
		return 8
	}
	if gate, ok := strings.CutPrefix(cfg.Auth, "gate-"); ok {
		c, err := net.DialTimeout("tcp4", gate, time.Second)
		if err != nil {
			return 9
		}
		fmt.Fprintln(c, path)
		_, err = io.ReadFull(c, make([]byte, 1))
		c.Close()
		if err != nil {
			return 10
		}
	}
	l, err := net.Listen("tcp4", cfg.Socks5.Listen)
	if err != nil {
		return 11
	}
	defer l.Close()
	if cfg.Auth == "runtime" {
		for range 2 { // readiness, then the test's first connection
			c, err := l.Accept()
			if err != nil {
				return 12
			}
			_ = c.Close()
		}
		fmt.Fprintln(os.Stderr, "QUIC timeout", cfg.Socks5.Username, cfg.Socks5.Password, string(raw))
	}
	time.Sleep(20 * time.Second)
	return 0
}

func fakeConfig(t *testing.T) spec.XrayBridgeConfig {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	info, err := xraypin.InspectBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	return spec.XrayBridgeConfig{Enabled: true, BinaryPath: path, SHA256: info.SHA256}
}

func startClients(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.Node, service bool) (*Process, map[string]Endpoint, error) {
	s := spec.Default()
	s.OMHYBridge, s.Nodes = cfg, nodes
	plan, err := compile.Prepare(s)
	if err != nil {
		return nil, nil, err
	}
	return Start(ctx, cfg, plan.OMHY, service)
}

func TestStartFiltersCapsAndPinsBeforeWriting(t *testing.T) {
	root := privateTestRoot(t)
	cfg := fakeConfig(t)
	cfg.SHA256 = strings.Repeat("0", 64)
	node := clientNode("one", "private", nil)
	native := clientNode("native", "native", map[string]any{"type": "hysteria2"})
	for _, tc := range []struct {
		cfg   spec.XrayBridgeConfig
		nodes []spec.Node
	}{{spec.XrayBridgeConfig{}, []spec.Node{node}}, {cfg, []spec.Node{native}}} {
		if p, m, err := startClients(t.Context(), tc.cfg, tc.nodes, false); p != nil || m != nil || err != nil {
			t.Fatal("unused bridge incurred startup work")
		}
	}
	nodes := []spec.Node{native}
	for i := range 17 {
		node.ID = strconv.Itoa(i)
		nodes = append(nodes, node)
	}
	for n, want := range map[int]string{16: "SHA-256", 17: "16"} {
		if p, m, err := startClients(t.Context(), cfg, nodes[:n+1], false); p != nil || m != nil || err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%d clients: %v", n, err)
		}
	}
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preflight created secrets")
	}
}

func TestStartFailureIsAtomicAndRedacted(t *testing.T) {
	root := privateTestRoot(t)
	cfg := fakeConfig(t)
	for _, auth := range []string{"exit-secret", "invalid", "stall"} {
		nodes := []spec.Node{clientNode("a", "normal", nil), clientNode("b", auth, map[string]any{"obfs": map[string]any{"type": "blink", "password": obfsSecret}})}
		if auth == "invalid" {
			nodes[1].Detour = "a"
		}
		timeout := 3 * time.Second
		if auth == "stall" {
			timeout = 500 * time.Millisecond
		}
		ctx, cancel := context.WithTimeout(t.Context(), timeout)
		p, m, err := startClients(ctx, cfg, nodes, false)
		cancel()
		if err == nil || p != nil || m != nil {
			t.Fatal("partial success")
		}
		for _, s := range []string{"exit-secret", obfsSecret, "auth:", "socks5:", root} {
			if strings.Contains(err.Error(), s) {
				t.Fatal("error exposed private data")
			}
		}
		if auth == "stall" && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		if auth == "exit-secret" && !strings.Contains(err.Error(), "退出") {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatalf("%s: startup leaked a run", auth)
		}
	}
}

type startResult struct {
	p         *Process
	endpoints map[string]Endpoint
	err       error
}

func TestMultiClientDeletesEachConfigBeforeBatchReady(t *testing.T) {
	root := privateTestRoot(t)
	t.Setenv("FERRY_TEST_PRIVATE", "hidden")
	gate, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	gate.SetDeadline(time.Now().Add(4 * time.Second))
	cfg := fakeConfig(t)
	nodes := []spec.Node{clientNode("a", "gate-"+gate.Addr().String(), nil), clientNode("other", "other", map[string]any{"type": "hysteria2"}), clientNode("b", "ready", nil)}
	ch := make(chan startResult, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { p, eps, err := startClients(ctx, cfg, nodes, false); ch <- startResult{p, eps, err} }()
	c, err := gate.Accept()
	if err != nil {
		cancel()
		res := <-ch
		res.p.Close()
		t.Fatalf("gated child: %v / %v", err, res.err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	path, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	path = strings.TrimSpace(path)
	if filepath.Dir(filepath.Dir(path)) != root || filepath.Base(path) != "omhy-0.yaml" {
		t.Fatal("invalid run location")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		entries, err := os.ReadDir(filepath.Dir(path))
		if err == nil && len(entries) == 1 && entries[0].Name() == filepath.Base(path) {
			break
		}
		if time.Now().After(deadline) {
			_, statErr := os.Stat(configPath(filepath.Dir(path), 1))
			t.Fatalf("ready sibling check: readdir %d %v, stat %v", len(entries), err, statErr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err = c.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	res := <-ch
	if res.err != nil {
		t.Fatal(res.err)
	}
	defer res.p.Close()
	if len(res.p.children) != 2 || len(res.endpoints) != 2 || res.endpoints["a"].Port == res.endpoints["b"].Port || res.endpoints["a"].Username == res.endpoints["b"].Username {
		t.Fatal("incorrect process or endpoint assignment")
	}
	if entries, err := os.ReadDir(res.p.dir.path); err != nil || len(entries) != 0 {
		t.Fatal("ready client YAML still on disk")
	}
	checkParallelClose(t, res)
}

func checkParallelClose(t *testing.T, res startResult) {
	t.Helper()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := res.p.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err := os.Stat(res.p.dir.path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("directory survived close")
	}
	for _, p := range res.p.children {
		select {
		case <-p.Done():
		default:
			t.Fatal("unreaped process")
		}
	}
	for _, ep := range res.endpoints {
		if c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", ep.Port), 100*time.Millisecond); err == nil {
			c.Close()
			t.Fatal("listener survived close")
		}
	}
}

func TestWatchKeepsLiveSiblingsAfterOneExit(t *testing.T) {
	privateTestRoot(t)
	nodes := []spec.Node{clientNode("first", "normal", nil), clientNode("last", "runtime", nil)}
	p, eps, err := startClients(t.Context(), fakeConfig(t), nodes, false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	exits, messages, stopped := observeClients(ctx, p)
	if err := p.children[0].Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exits:
	case <-ctx.Done():
		t.Fatal("missed first child exit")
	}
	ep := eps["last"]
	c, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", ep.Port), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	select {
	case msg := <-messages:
		if !strings.Contains(msg, "超时") || strings.Contains(msg, ep.Username) || strings.Contains(msg, ep.Password) || strings.Contains(msg, "runtime") {
			t.Fatal("lost or unsafe runtime diagnostic")
		}
	case <-ctx.Done():
		t.Fatal("sibling diagnostics stopped after first exit")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("watchers survived cancellation")
	}
}

func observeClients(ctx context.Context, p *Process) (<-chan struct{}, <-chan string, <-chan struct{}) {
	exits, messages, stopped := make(chan struct{}, 2), make(chan string, 8), make(chan struct{})
	go func() {
		defer close(stopped)
		p.Watch(ctx, func(detail string, exited bool) {
			if exited {
				exits <- struct{}{}
			} else {
				messages <- detail
			}
		})
	}()
	return exits, messages, stopped
}
