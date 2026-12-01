//go:build windows

package ipc

import (
	"context"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

func (p *Process) RuleSetList(ctx context.Context) ([]telemetry.RuleSetInfo, error) {
	client, err := p.ensureClient(ctx)
	if err != nil {
		return nil, err
	}
	return client.RuleSetList(ctx)
}
func (p *Process) RuleSetUpdate(ctx context.Context, id string) error {
	client, err := p.ensureClient(ctx)
	if err != nil {
		return err
	}
	return client.RuleSetUpdate(ctx, id)
}
func (p *Process) RuleSetSync(ctx context.Context, sets []spec.RuleSet) error {
	client, err := p.ensureClient(ctx)
	if err != nil {
		return err
	}
	return client.RuleSetSync(ctx, sets)
}
func (p *Process) RuleSetDelete(ctx context.Context, id string) error {
	client, err := p.ensureClient(ctx)
	if err != nil {
		return err
	}
	return client.RuleSetDelete(ctx, id)
}
func (p *Process) RuleSetSetMirror(ctx context.Context, prefix string) error {
	client, err := p.ensureClient(ctx)
	if err != nil {
		return err
	}
	return client.RuleSetSetMirror(ctx, prefix)
}
