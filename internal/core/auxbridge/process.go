// Package auxbridge manages sandboxed auxiliary processes and authenticated
// loopback SOCKS5 endpoints shared by the protocol-specific bridges.
package auxbridge

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"ferry/internal/spec"
	"ferry/internal/wintrust"
	"ferry/internal/xraypin"
)

// LockBinary keeps the verified executable pinned until the caller has started
// all children from its FinalPath and closed the returned handle.
func LockBinary(cfg spec.XrayBridgeConfig) (*wintrust.VerifiedFile, error) {
	file, err := xraypin.LockBinary(cfg.BinaryPath, cfg.SHA256)
	if err != nil {
		return nil, errors.New("辅核可执行文件路径或 SHA-256 校验失败，请检查文件与锁定值")
	}
	return file, nil
}

// Process supervises one sandboxed auxiliary executable.
type Process struct {
	cmd         *exec.Cmd
	sandbox     *sandboxHandle
	done        chan struct{}
	diagnostics chan string
	tail        []string // written by the sole stderr reader, published by closing done
	closeOnce   sync.Once
	closeErr    error
}

type sandboxLauncher struct {
	configure func(*exec.Cmd, string, []byte, bool) error
	start     func(*exec.Cmd) error
	attach    func(int) (*sandboxHandle, error)
}

// Launch starts a pinned executable with only the child runtime environment.
// A non-nil stdin selects Xray's in-memory config and asset directory.
func Launch(path string, args []string, stdin []byte, serviceMode bool) (*Process, error) {
	launcher := sandboxLauncher{configureSandboxCmd, (*exec.Cmd).Start, attachSandbox}
	return launcher.launch(path, args, stdin, serviceMode)
}

func (launch sandboxLauncher) launch(path string, args []string, stdin []byte, serviceMode bool) (*Process, error) {
	cmd := exec.Command(path, args...)
	defer closeSandboxCmdToken(cmd)
	if err := launch.configure(cmd, path, stdin, serviceMode); err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, errors.New("无法建立辅核诊断通道")
	}
	if err := launch.start(cmd); err != nil {
		return nil, errors.New("启动本地辅核失败，请检查可执行文件版本")
	}
	sb, err := launch.attach(cmd.Process.Pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	p := &Process{cmd: cmd, sandbox: sb, done: make(chan struct{}), diagnostics: make(chan string, 4)}
	go func() {
		p.drain(stderr) // StderrPipe must reach EOF before Wait closes it.
		_ = cmd.Wait()
		close(p.done)
		close(p.diagnostics)
	}()
	return p, nil
}

func configureRuntime(cmd *exec.Cmd, path string, stdin []byte) {
	cmd.Dir = filepath.Dir(path)
	cmd.Env = []string{"GOMEMLIMIT=64MiB", "GOGC=50"}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
		cmd.Env = append(cmd.Env, "XRAY_LOCATION_ASSET="+cmd.Dir)
	}
}

// Done is closed after the child has been reaped.
func (p *Process) Done() <-chan struct{} { return p.done }

// BinaryPath is the resolved image path supplied to Launch.
func (p *Process) BinaryPath() string { return p.cmd.Path }

// PID returns the OS process ID of the launched child, or 0 if unavailable.
func (p *Process) PID() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

// CheckRunning checks for an exit between readiness and startup handoff.
func (p *Process) CheckRunning() error {
	select {
	case <-p.done:
		return p.startupExit()
	default:
		return nil
	}
}

// Close terminates the Job and any remaining process. Concurrent callers all
// wait for the same cleanup result, including when the child already exited.
func (p *Process) Close() error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.closeErr = errors.Join(p.closeErr, p.sandbox.close())
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
		if p.done != nil {
			select {
			case <-p.done:
			case <-time.After(2 * time.Second):
				p.closeErr = errors.Join(p.closeErr, errors.New("等待辅核进程退出超时"))
			}
		}
	})
	return p.closeErr
}

// CloseAll closes every child in parallel, collecting all cleanup errors.
func CloseAll(processes []*Process) error {
	errs := make([]error, len(processes))
	var wg sync.WaitGroup
	for i, p := range processes {
		wg.Go(func() { errs[i] = p.Close() })
	}
	wg.Wait()
	return errors.Join(errs...)
}
