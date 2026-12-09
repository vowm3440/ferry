package main

import (
	"context"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

func (a *adapter) CurrentSelections(ctx context.Context) (map[string]string, error) {
	return a.core.CurrentSelections(ctx)
}

func (a *adapter) LatencyTest(ctx context.Context, ids []string) (map[string]int, error) {
	return a.core.LatencyTest(ctx, ids)
}
func (a *adapter) Connections(ctx context.Context) ([]telemetry.Connection, error) {
	return a.core.Connections(ctx)
}
func (a *adapter) CloseConnection(ctx context.Context, id string) error {
	return a.core.CloseConnection(ctx, id)
}
func (a *adapter) Logs(ctx context.Context, after int64, limit int) ([]telemetry.LogEntry, error) {
	return a.core.Logs(ctx, after, limit)
}
func (a *adapter) LogPage(ctx context.Context, q telemetry.LogPageRequest) (telemetry.LogPage, error) {
	return a.core.LogPage(ctx, q)
}
func (a *adapter) SetLogLevel(ctx context.Context, level string) error {
	return a.core.SetLogLevel(ctx, level)
}
func (a *adapter) InspectExit(ctx context.Context, nodeID string) (telemetry.ExitInfo, error) {
	return a.core.InspectExit(ctx, nodeID)
}

func (a *adapter) TestRule(ctx context.Context, input telemetry.RuleTestRequest) (telemetry.RuleTestResult, error) {
	return a.core.TestRule(ctx, input)
}

func (a *adapter) RuleSetList(ctx context.Context) ([]telemetry.RuleSetInfo, error) {
	return a.core.RuleSetList(ctx)
}
func (a *adapter) RuleSetUpdate(ctx context.Context, id string) error {
	return a.core.RuleSetUpdate(ctx, id)
}
func (a *adapter) RuleSetSync(ctx context.Context, sets []spec.RuleSet) error {
	return a.core.RuleSetSync(ctx, sets)
}
func (a *adapter) RuleSetDelete(ctx context.Context, id string) error {
	return a.core.RuleSetDelete(ctx, id)
}
func (a *adapter) RuleSetSetMirror(ctx context.Context, prefix string) error {
	return a.core.RuleSetSetMirror(ctx, prefix)
}
