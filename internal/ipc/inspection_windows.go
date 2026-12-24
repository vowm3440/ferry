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
func (p *Process) ConnectionsJSON(ctx context.Context) ([]byte, error) {
	client := p.currentClient()
	if client == nil {
		return []byte("[]"), nil
	}
	return client.ConnectionsJSON(ctx)
}
func (p *Process) CloseConnection(ctx context.Context, id string) error {
	client := p.currentClient()
	if client == nil {
		return errors.New("内核尚未启动")
	}
	return client.CloseConnection(ctx, id)
}
func (p *Process) Logs(ctx context.Context, after int64, limit int) ([]telemetry.LogEntry, error) {
	page, err := p.LogPage(ctx, telemetry.LogPageRequest{After: after, Limit: limit})
	return page.Entries, err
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
