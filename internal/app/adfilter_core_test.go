package app

import (
	"context"
	"testing"

	"ferry/internal/ipc"
	"ferry/internal/spec"
	"ferry/internal/telemetry"
)

type adFilterSnapshotRemote struct{ remoteFixture }

func (*adFilterSnapshotRemote) AdFilterSnapshot(context.Context) (telemetry.AdFilterSnapshot, error) {
	return telemetry.AdFilterSnapshot{Mode: "basic", DNSBlocked: 2, TotalBlocked: 2}, nil
}

func TestCoreExposesAdFilterSnapshot(t *testing.T) {
	session := NewSession(&adFilterSnapshotRemote{remoteFixture: remoteFixture{state: ipc.State{Status: "running"}}})
	session.config.AdFiltering = &spec.AdFilteringConfig{Mode: "basic"}
	core, _, _ := session.Services()
	snapshot, err := core.AdFilterSnapshot(context.Background())
	if err != nil || snapshot.Mode != "basic" || snapshot.TotalBlocked != 2 {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
}
