package xraybridge

import (
	"context"
	"errors"
	"fmt"

	"ferry/internal/core/auxbridge"
	"ferry/internal/spec"
)

// Process supervises a running sandboxed local xray-core auxiliary bridge.
type Process = auxbridge.Process

var launcher = auxbridge.Launch

// Start verifies the pinned image and serves all Xray-only nodes with one child.
func Start(ctx context.Context, cfg spec.XrayBridgeConfig, nodes []spec.ParsedNode, serviceMode bool) (*Process, map[string]Endpoint, error) {
	if !cfg.Enabled || len(nodes) == 0 {
		return nil, nil, nil
	}
	binary, err := auxbridge.LockBinary(cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("Xray %w", err)
	}
	defer binary.Close()
	endpoints, epMap, err := auxbridge.AllocateEndpoints(nodes)
	if err != nil {
		return nil, nil, err
	}
	cfgJSON, err := BuildConfig(nodes, endpoints)
	if err != nil {
		return nil, nil, err
	}
	proc, err := launcher(binary.FinalPath(), []string{"run", "-c", "stdin:"}, cfgJSON, serviceMode)
	if err != nil {
		return nil, nil, fmt.Errorf("Xray %w", err)
	}
	if err := proc.WaitReady(ctx, endpoints); err != nil {
		return nil, nil, fmt.Errorf("Xray %w", errors.Join(err, proc.Close()))
	}
	return proc, epMap, nil
}
