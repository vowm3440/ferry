package main

import (
	"context"
	"encoding/json"

	"ferry/internal/core/host"
	"ferry/internal/ipc"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

type adapter struct{ core *host.Host }

func (a *adapter) AdFilterSnapshot(ctx context.Context) (telemetry.AdFilterSnapshot, error) {
	return a.core.AdFilterSnapshot(ctx)
}

func (a *adapter) PreviewAdList(ctx context.Context, content string) (telemetry.AdListImportPreview, error) {
	return a.core.PreviewAdList(ctx, []byte(content))
}

func (a *adapter) Status() ipc.State {
	s := a.core.Status()
	return ipc.State{
		Status: s.Status, Mode: s.Mode, UptimeMs: s.UptimeMs, MemoryBytes: s.MemoryBytes,
		Version: s.Version, CoreVersion: s.CoreVersion, ServiceMode: s.ServiceMode,
		TunEnabled: &s.TunEnabled, MixedPort: s.MixedPort, RestartCount: s.RestartCount,
		CoreInstanceID: s.CoreInstanceID, StartupDigest: s.StartupDigest, LogLevel: s.LogLevel, Error: s.Error,
	}
}

func (a *adapter) Start(ctx context.Context, raw json.RawMessage) error {
	s, err := spec.Decode(raw)
	if err != nil {
		return ipc.NewUserError(err.Error())
	}
	return a.core.Start(ctx, s)
}
func (a *adapter) Stop(ctx context.Context) error { return a.core.Stop(ctx) }
func (a *adapter) StartInstance(ctx context.Context, raw json.RawMessage) (string, error) {
	s, err := spec.Decode(raw)
	if err != nil {
		return "", ipc.NewUserError(err.Error())
	}
	return a.core.StartInstance(ctx, s)
}
func (a *adapter) ReserveStart(ctx context.Context) (string, error) {
	return a.core.ReserveStart(ctx)
}
func (a *adapter) StartReserved(ctx context.Context, raw json.RawMessage, claim string) (string, error) {
	s, err := spec.Decode(raw)
	if err != nil {
		return "", ipc.NewUserError(err.Error())
	}
	return a.core.StartReserved(ctx, s, claim)
}
func (a *adapter) CancelStart(ctx context.Context, claim string) error {
	return a.core.CancelStart(ctx, claim)
}
func (a *adapter) StopInstance(ctx context.Context, id string) error {
	return a.core.StopInstance(ctx, id)
}
func (a *adapter) SetMode(ctx context.Context, mode string) error { return a.core.SetMode(ctx, mode) }
func (a *adapter) SelectNode(ctx context.Context, group, node string) error {
	return a.core.SelectNode(ctx, group, node)
}
func (a *adapter) Snapshot(ctx context.Context) (ipc.Traffic, error) {
	s, err := a.core.Snapshot(ctx)
	top := make([]ipc.AppUsage, len(s.TopApps))
	for i, app := range s.TopApps {
		top[i] = ipc.AppUsage{Name: app.Name, TotalBytes: app.TotalBytes, Conns: app.Conns}
	}
	return ipc.Traffic{
		Up: s.Up, Down: s.Down, ActiveConns: s.ActiveConns, TotalUp: s.TotalUp,
		TotalDown: s.TotalDown, MemoryBytes: s.MemoryBytes, UpHistory: s.UpHistory,
		DownHistory: s.DownHistory, TopApps: top,
	}, err
}
