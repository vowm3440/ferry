//go:build !windows

package auxbridge

import (
	"errors"
	"os/exec"
)

type sandboxHandle struct{}

func configureSandboxCmd(cmd *exec.Cmd, binPath string, stdin []byte, service bool) error {
	if _, err := IsRestricted(service); err != nil {
		return err
	}
	configureRuntime(cmd, binPath, stdin)
	return nil
}

func closeSandboxCmdToken(*exec.Cmd) {}

func attachSandbox(int) (*sandboxHandle, error) {
	return &sandboxHandle{}, nil
}

func (s *sandboxHandle) close() error { return nil }

// IsRestricted rejects service launches where the Windows sandbox is unavailable.
func IsRestricted(serviceMode bool) (bool, error) {
	if serviceMode {
		return false, errors.New("辅核服务模式需要 Windows 沙箱")
	}
	return false, nil
}
