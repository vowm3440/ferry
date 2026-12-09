package xraybridge

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"ferry/internal/xraypin"
	"net"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// Process supervises a running sandboxed local xray-core auxiliary bridge.
type Process struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	sandbox *sandboxHandle
	done    chan error
	closed  bool
}

// Start verifies the pinned xray binary, allocates authenticated loopback SOCKS5
// ports for any Xray-only nodes in nodes, and launches the sandboxed child process.
func Start(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.Node, serviceMode bool) (*Process, map[string]Endpoint, error) {
	bridged := filterBridgedNodes(nodes)
	if len(bridged) == 0 || !cfg.Enabled {
		return nil, nil, nil
	}
	binary, err := xraypin.LockBinary(cfg.BinaryPath, cfg.SHA256)
	if err != nil {
		return nil, nil, err
	}
	defer binary.Close()
	endpoints, epMap, err := allocateEndpoints(bridged)
	if err != nil {
		return nil, nil, err
	}
	cfgJSON, err := BuildConfig(bridged, endpoints)
	if err != nil {
		return nil, nil, err
	}
	proc, err := launcher.launch(binary.FinalPath(), cfgJSON, serviceMode)
	if err != nil {
		return nil, nil, err
	}
	if err := waitPortReady(ctx, endpoints[0].Port, proc.done); err != nil {
		_ = proc.Close()
		return nil, nil, err
	}
	return proc, epMap, nil
}

// Close terminates the sandboxed xray-core process and releases its Job Object.
func (p *Process) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	sb := p.sandbox
	cmd := p.cmd
	done := p.done
	p.mu.Unlock()
	if sb != nil {
		sb.close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	return nil
}

func filterBridgedNodes(nodes []spec.Node) []spec.Node {
	var out []spec.Node
	for _, n := range nodes {
		if policy.NeedsXrayBridge(n.Outbound) {
			out = append(out, n)
		}
	}
	return out
}

func allocateEndpoints(nodes []spec.Node) ([]Endpoint, map[string]Endpoint, error) {
	list := make([]Endpoint, 0, len(nodes))
	byID := make(map[string]Endpoint, len(nodes))
	for _, n := range nodes {
		port, err := pickLoopbackPort()
		if err != nil {
			return nil, nil, err
		}
		user, pass, err := randomAuthPair()
		if err != nil {
			return nil, nil, err
		}
		ep := Endpoint{NodeID: n.ID, Port: port, Username: user, Password: pass}
		list = append(list, ep)
		byID[n.ID] = ep
	}
	return list, byID, nil
}

func pickLoopbackPort() (uint16, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, errors.New("无法为 Xray 辅核分配本机回环端口")
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()
	return port, nil
}

func randomAuthPair() (string, string, error) {
	var buf [36]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", "", errors.New("无法生成 Xray 桥接随机凭据")
	}
	return base64.RawURLEncoding.EncodeToString(buf[:18]), base64.RawURLEncoding.EncodeToString(buf[18:]), nil
}

type sandboxLauncher struct {
	configure func(*exec.Cmd, string, []byte, bool) error
	start     func(*exec.Cmd) error
	attach    func(int) (*sandboxHandle, error)
}

var launcher = sandboxLauncher{configureSandboxCmd, (*exec.Cmd).Start, attachSandbox}

func (launch sandboxLauncher) launch(binPath string, cfgJSON []byte, serviceMode bool) (*Process, error) {
	cmd := exec.Command(binPath, "run", "-c", "stdin:")
	defer closeSandboxCmdToken(cmd)
	if err := launch.configure(cmd, binPath, cfgJSON, serviceMode); err != nil {
		return nil, err
	}
	if err := launch.start(cmd); err != nil {
		return nil, errors.New("启动本地 Xray 辅核失败，请确认 xray.exe 版本正常")
	}
	sb, err := launch.attach(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	return &Process{cmd: cmd, sandbox: sb, done: done}, nil
}

func waitPortReady(ctx context.Context, port uint16, done <-chan error) error {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			return errors.New("Xray 辅核启动后意外退出，请检查 xray-core 版本是否支持 XHTTP / VLESS-Encryption")
		default:
		}
		conn, err := net.DialTimeout("tcp4", addr, 150*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		time.Sleep(60 * time.Millisecond)
	}
	return errors.New("等待 Xray 辅核本地端口就绪超时")
}
