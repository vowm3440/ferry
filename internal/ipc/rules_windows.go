//go:build windows

package ipc

import (
	"context"
	"ferry/internal/telemetry"
)

func (p *Process) TestRule(ctx context.Context, input telemetry.RuleTestRequest) (telemetry.RuleTestResult, error) {
	client, err := p.ensureClient(ctx)
	if err != nil {
		return telemetry.RuleTestResult{}, err
	}
	return client.TestRule(ctx, input)
}
