//go:build windows

package ipc

import (
	"context"
	"errors"
	"ferry/internal/telemetry"
)

func (p *Process) LatencyTest(ctx context.Context, ids []string) (map[string]int, error) {
	client := p.currentClient()
	if client == nil {
		return nil, errors.New("内核尚未启动")
	}
	return client.LatencyTest(ctx, ids)
}
func (p *Process) Connections(ctx context.Context) ([]telemetry.Connection, error) {
	client := p.currentClient()
	if client == nil {
		return []telemetry.Connection{}, nil
	}
	return client.Connections(ctx)
}
func (p *Process) CloseConnection(ctx context.Context, id string) error {
	client := p.currentClient()
	if client == nil {
		return errors.New("内核尚未启动")
	}
	return client.CloseConnection(ctx, id)
}
func (p *Process) Logs(ctx context.Context, after int64, limit int) ([]telemetry.LogEntry, error) {
	p.mu.Lock()
	client, base := p.client, p.logBase
	p.mu.Unlock()
	if client == nil {
		return []telemetry.LogEntry{}, nil
	}
	entries, err := client.Logs(ctx, max(0, after-base), limit)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	for i := range entries {
		entries[i].Seq += base
		p.logHigh = max(p.logHigh, entries[i].Seq)
	}
	p.mu.Unlock()
	return entries, nil
}
func (p *Process) SetLogLevel(ctx context.Context, level string) error {
	client := p.currentClient()
	if client == nil {
		return errors.New("内核尚未启动")
	}
	return client.SetLogLevel(ctx, level)
}
func (p *Process) InspectExit(ctx context.Context, nodeID string) (telemetry.ExitInfo, error) {
	client := p.currentClient()
	if client == nil {
		return telemetry.ExitInfo{}, errors.New("内核尚未启动")
	}
	return client.InspectExit(ctx, nodeID)
}
