//go:build !windows

package xraybridge

import (
	"bytes"
	"os/exec"
	"path/filepath"
)

type sandboxHandle struct{}

func configureSandboxCmd(cmd *exec.Cmd, binPath string, cfgJSON []byte) {
	cmd.Stdin = bytes.NewReader(cfgJSON)
	cmd.Dir = filepath.Dir(binPath)
	cmd.Env = []string{"XRAY_LOCATION_ASSET=" + filepath.Dir(binPath), "GOMEMLIMIT=16MiB", "GOGC=30"}
}

func closeSandboxCmdToken(*exec.Cmd) {}

func attachSandbox(int) (*sandboxHandle, error) {
	return &sandboxHandle{}, nil
}

func (s *sandboxHandle) close() {}
