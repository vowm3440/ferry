package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"ferry/internal/telemetry"
)

func TestLogSnapshotCatchesUpInactivePageAndKeepsGUILogs(t *testing.T) {
	s, fixture := configured(t)
	remote := &inspectedRemote{remoteFixture: *fixture}
	s.remote = remote
	s.EnableTelemetryDemandGate()
	s.AppendAppLog("info", "local diagnostic")
	for i := 1; i <= 730; i++ {
		remote.logs = append(remote.logs, telemetry.LogEntry{Seq: int64(i), Message: fmt.Sprint(i)})
	}
	entries, err := s.Logs().Snapshot(context.Background(), 5000)
	if err != nil || len(entries) != 731 || entries[0].Message != "local diagnostic" || entries[730].Message != "730" {
		t.Fatalf("incomplete snapshot after inactivity: count=%d err=%v", len(entries), err)
	}
}

type changingLogRemote struct {
	inspectedRemote
	pages  int
	onRead func(telemetry.LogPageRequest, int)
}

func (r *changingLogRemote) LogPage(ctx context.Context, q telemetry.LogPageRequest) (telemetry.LogPage, error) {
	r.pages++
	if r.onRead != nil {
		r.onRead(q, r.pages)
	}
	return r.inspectedRemote.LogPage(ctx, q)
}

func logLines(first, last int) []telemetry.LogEntry {
	var rows []telemetry.LogEntry
	for n := first; n <= last; n++ {
		rows = append(rows, telemetry.LogEntry{Seq: int64(n), Message: fmt.Sprint(n)})
	}
	return rows
}

func TestLogExportFixesUpperBoundAcrossConcurrentWrites(t *testing.T) {
	s, _ := configured(t)
	remote := &changingLogRemote{}
	s.remote = remote
	remote.logs = logLines(1, 5000)
	remote.onRead = func(q telemetry.LogPageRequest, n int) {
		if n > 1 && (q.Through != 5000 || q.Source != "fixture") {
			t.Fatal("lost frozen bound", q)
		}
		if n == 2 {
			remote.logs = append(remote.logs[1:], logLines(5001, 5001)...)
		}
	}
	p := filepath.Join(t.TempDir(), "snapshot.jsonl")
	if err := s.Logs().Export(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil || bytes.Count(data, []byte{'\n'}) != 5000 || bytes.Contains(data, []byte(`"5001"`)) || remote.pages != 25 {
		t.Fatal("incorrect bounded export", remote.pages, err)
	}
}

func TestOverwrittenLogPageAbortsExportWithoutPublishingPrefix(t *testing.T) {
	s, _ := configured(t)
	remote := &changingLogRemote{}
	s.remote = remote
	remote.logs = logLines(1, 450)
	s.AppendAppLog("info", "local")
	remote.onRead = func(_ telemetry.LogPageRequest, n int) {
		if n == 2 {
			remote.logs = remote.logs[250:]
		}
	}
	dir := t.TempDir()
	if err := s.Logs().Export(context.Background(), filepath.Join(dir, "lost.jsonl")); !errors.Is(err, errLogGap) {
		t.Fatalf("missing overwrite error: %v", err)
	}
	files, _ := os.ReadDir(dir)
	if len(files) != 0 || len(s.inspection.logs) != 1 || s.inspection.logCursor != 0 {
		t.Fatal("published partial snapshot")
	}
}

func TestStoppedAndConcurrentLogDrainsKeepSingleOrderedRing(t *testing.T) {
	s, _ := configured(t)
	r := &inspectedRemote{logs: logLines(1, 720)}
	s.remote = r
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() { defer wg.Done(); s.ResetTelemetryOnStop(context.Background()) }()
	}
	wg.Wait()
	if len(s.inspection.logs) != 720 {
		t.Fatal("stop flush lost backlog", len(s.inspection.logs))
	}
	for i, e := range s.inspection.logs {
		if e.Seq != int64(i+1) || e.Message != fmt.Sprint(i+1) {
			t.Fatal("overlap or lost order", i)
		}
	}
}

func TestBackgroundLogOverrunIsReportedBeforeExport(t *testing.T) {
	s, _ := configured(t)
	r := &inspectedRemote{logs: logLines(1, 3)}
	s.remote = r
	if err := s.pollLogs(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	r.logs = logLines(11, 50)
	if err := s.pollLogs(t.Context(), false); !errors.Is(err, errLogGap) {
		t.Fatal("missed overwrite", err)
	}
	path := filepath.Join(t.TempDir(), "retained.jsonl")
	if err := s.Logs().Export(t.Context(), path); !errors.Is(err, errLogGap) {
		t.Fatal("export hid previous loss", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published after overwrite", err)
	}
	if err := s.Logs().Export(t.Context(), path); err != nil {
		t.Fatal("could not export confirmed retained tail", err)
	}
}

type routedLogFixture struct {
	inspectedRemote
	page telemetry.LogPage
}

func (f *routedLogFixture) LogPage(context.Context, telemetry.LogPageRequest) (telemetry.LogPage, error) {
	return f.page, nil
}

func TestExportReportsOverwrittenRecordsAfterRouteReturns(t *testing.T) {
	s, _ := configured(t)
	f := &routedLogFixture{}
	s.remote = f
	for _, p := range []telemetry.LogPage{
		{Source: "process/1", Oldest: 1, High: 10, Entries: logLines(1, 10)},
		{Source: "service/2", Oldest: 11, High: 11, Entries: logLines(11, 11)},
	} {
		f.page = p
		if _, err := s.Logs().Snapshot(t.Context(), 5000); err != nil {
			t.Fatal(err)
		}
	}
	// The old process kept writing after native seq 10. Its first 89 unread
	// records have been rotated out; the router offset is now 11 - 10 = 1.
	f.page = telemetry.LogPage{Source: "process/3", Oldest: 101, High: 112, Entries: logLines(101, 112)}
	path := filepath.Join(t.TempDir(), "partial.jsonl")
	if err := s.Logs().Export(t.Context(), path); !errors.Is(err, errLogGap) {
		t.Fatalf("source switch concealed gap: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial export published")
	}
}

func TestTrimLogsCompactsAndClearsDiscardedTail(t *testing.T) {
	backing := make([]telemetry.LogEntry, telemetry.LogCapacity+3)
	for index := range backing {
		backing[index].Seq = int64(index + 1)
	}
	first := &backing[0]
	state := inspectionState{logs: backing}
	state.trimLogs()
	if &state.logs[0] != first || len(state.logs) != telemetry.LogCapacity || state.logs[0].Seq != 4 || state.logs[len(state.logs)-1].Seq != telemetry.LogCapacity+3 {
		t.Fatal("log compaction retained the wrong entries")
	}
	for _, entry := range state.logs[:cap(state.logs)][len(state.logs):] {
		if entry != (telemetry.LogEntry{}) {
			t.Fatal("discarded log references were not cleared")
		}
	}
}
