package host

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ferry/internal/core/compile"
	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	M "github.com/sagernet/sing/common/metadata"
)

type testTrafficController struct {
	mu       sync.Mutex
	upload   int64
	download int64
	metadata []*trafficcontrol.TrackerMetadata
	trackers map[uuid.UUID]trafficcontrol.Tracker
	reads    int
	read     func(int) []*trafficcontrol.TrackerMetadata
	closeAll func()
	closed   int
}

func (f *testTrafficController) Total() (int64, int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.upload, f.download
}

func (f *testTrafficController) Connections() []*trafficcontrol.TrackerMetadata {
	f.mu.Lock()
	f.reads++
	read, reads, metadata := f.read, f.reads, f.metadata
	f.mu.Unlock()
	if read != nil {
		return read(reads)
	}
	return metadata
}

func (f *testTrafficController) ConnectionsLen() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.metadata)
}

func (f *testTrafficController) Connection(id uuid.UUID) trafficcontrol.Tracker {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.trackers[id]
}

func (f *testTrafficController) CloseAllConnections() {
	f.mu.Lock()
	f.closed++
	closeAll := f.closeAll
	trackers := make([]trafficcontrol.Tracker, 0, len(f.trackers))
	for _, tracker := range f.trackers {
		trackers = append(trackers, tracker)
	}
	f.mu.Unlock()
	if closeAll != nil {
		closeAll()
	}
	for _, tracker := range trackers {
		_ = tracker.Close()
	}
}

type testTrafficTracker struct {
	metadata *trafficcontrol.TrackerMetadata
	closed   atomic.Int32
}

func (f *testTrafficTracker) Metadata() *trafficcontrol.TrackerMetadata { return f.metadata }
func (f *testTrafficTracker) Close() error {
	f.closed.Add(1)
	return nil
}

func testConnectionMetadata(t *testing.T, id string, upload, download int64) *trafficcontrol.TrackerMetadata {
	t.Helper()
	parsed, err := uuid.FromString(id)
	if err != nil {
		t.Fatal(err)
	}
	up, down := new(atomic.Int64), new(atomic.Int64)
	up.Store(upload)
	down.Store(download)
	return &trafficcontrol.TrackerMetadata{ID: parsed,
		Metadata: adapter.InboundContext{Network: "tcp", Domain: "example.com", Inbound: "mixed", InboundType: "mixed",
			Destination: M.Socksaddr{Fqdn: "example.com", Port: 443}, ProcessInfo: &adapter.ConnectionOwner{ProcessPath: "C:\\Apps\\test.exe", UserId: -1}},
		CreatedAt: time.Unix(1767225600, 0), Upload: up, Download: down, Chain: []string{"test"}, Outbound: "test", OutboundType: "socks"}
}

func cacheTestHost(traffic *testTrafficController) (*Host, *instance) {
	h := New()
	running := &instance{traffic: traffic, started: time.Now(), ruleLookup: map[adapter.Rule]compile.RuleMeta{}}
	h.current = running
	return h, running
}

func TestConnectionsShareSnapshotAcrossCallersAndIsolateResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		metadata := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 8, 3)
		traffic := &testTrafficController{read: func(call int) []*trafficcontrol.TrackerMetadata {
			if call == 1 {
				close(entered)
				<-release
			}
			return []*trafficcontrol.TrackerMetadata{metadata}
		}}
		h, _ := cacheTestHost(traffic)
		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan error, 1)
		go func() { _, err := h.Snapshot(ctx); first <- err }()
		<-entered
		others := make(chan error, 8)
		for range cap(others) {
			go func() { _, err := h.Connections(t.Context()); others <- err }()
		}
		synctest.Wait()
		cancel()
		if err := <-first; err != errCanceled {
			t.Fatalf("canceled waiter returned %v", err)
		}
		close(release)
		for range cap(others) {
			if err := <-others; err != nil {
				t.Fatal(err)
			}
		}
		for range 2 {
			snapshot, err := h.Snapshot(t.Context())
			if err != nil || len(snapshot.TopApps) != 1 || snapshot.TopApps[0].TotalBytes != 11 {
				t.Fatalf("top apps: %+v, %v", snapshot.TopApps, err)
			}
			snapshot.TopApps[0].TotalBytes = 0
			connections, err := h.Connections(t.Context())
			if err != nil || len(connections) != 1 || connections[0].OutboundTag != "test" {
				t.Fatalf("connections: %+v, %v", connections, err)
			}
			if len(connections[0].Chain) != 1 || connections[0].Chain[0] != "test" {
				t.Fatalf("connection chain was changed by a prior caller: %+v", connections[0].Chain)
			}
			connections[0].Chain[0] = "mutated"
		}
		if traffic.reads != 1 {
			t.Fatalf("expected one shared snapshot, got %d", traffic.reads)
		}
		time.Sleep(connectionsCacheTTL)
		if _, err := h.Snapshot(t.Context()); err != nil || traffic.reads != 2 {
			t.Fatalf("snapshot expiry: reads=%d, err=%v", traffic.reads, err)
		}
	})
}

type countingRuleAction struct{}

func (countingRuleAction) Type() string   { return "route" }
func (countingRuleAction) String() string { return "route" }

type countingConnectionRule struct{ actions atomic.Int32 }

func (*countingConnectionRule) Match(*adapter.InboundContext) bool { return true }
func (*countingConnectionRule) String() string                     { return "benchmark-rule" }
func (*countingConnectionRule) Start() error                       { return nil }
func (*countingConnectionRule) Close() error                       { return nil }
func (*countingConnectionRule) Type() string                       { return "logical" }
func (r *countingConnectionRule) Action() adapter.RuleAction {
	r.actions.Add(1)
	return countingRuleAction{}
}

func TestConnectionRuleDetailIsFormattedOnce(t *testing.T) {
	rule := &countingConnectionRule{}
	_, err := mapRawConnection(rawConnection{Rule: rule}, map[adapter.Rule]compile.RuleMeta{
		rule: {RuleID: "r-test", RuleName: "Test rule", Kind: "rule"},
	})
	if err != nil || rule.actions.Load() != 1 {
		t.Fatalf("rule detail formatting calls=%d, err=%v; want one call", rule.actions.Load(), err)
	}
}

func TestConnectionsJSONMatchesProjectionAndReturnsOwnedBytes(t *testing.T) {
	metadata := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 8, 3)
	h, _ := cacheTestHost(&testTrafficController{metadata: []*trafficcontrol.TrackerMetadata{metadata}})
	connections, err := h.Connections(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(connections)
	if err != nil {
		t.Fatal(err)
	}
	first, err := h.ConnectionsJSON(t.Context())
	if err != nil || !bytes.Equal(first, want) {
		t.Fatalf("JSON projection differs: got=%s want=%s err=%v", first, want, err)
	}
	first[0] = 'x'
	second, err := h.ConnectionsJSON(t.Context())
	if err != nil || !bytes.Equal(second, want) {
		t.Fatalf("JSON bytes are shared with caller: got=%s want=%s err=%v", second, want, err)
	}
}

func TestConnectionsJSONInvalidatesWithTrafficSnapshot(t *testing.T) {
	first := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 1, 1)
	second := testConnectionMetadata(t, "22222222-3333-4444-8555-666666666666", 2, 2)
	traffic := &testTrafficController{read: func(call int) []*trafficcontrol.TrackerMetadata {
		if call == 1 {
			return []*trafficcontrol.TrackerMetadata{first}
		}
		return []*trafficcontrol.TrackerMetadata{second}
	}}
	h, _ := cacheTestHost(traffic)
	initial, err := h.ConnectionsJSON(t.Context())
	if err != nil || !bytes.Contains(initial, []byte(first.ID.String())) {
		t.Fatalf("initial JSON snapshot: %s, %v", initial, err)
	}
	if err := h.CloseConnection(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	updated, err := h.ConnectionsJSON(t.Context())
	if err != nil || !bytes.Contains(updated, []byte(second.ID.String())) || traffic.reads != 2 {
		t.Fatalf("invalidated JSON snapshot: reads=%d body=%s err=%v", traffic.reads, updated, err)
	}
}

func TestCloseInvalidatesPendingSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		first := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 1, 1)
		second := testConnectionMetadata(t, "22222222-3333-4444-8555-666666666666", 2, 2)
		traffic := &testTrafficController{read: func(call int) []*trafficcontrol.TrackerMetadata {
			if call == 1 {
				close(entered)
				<-release
				return []*trafficcontrol.TrackerMetadata{first}
			}
			return []*trafficcontrol.TrackerMetadata{second}
		}}
		h, _ := cacheTestHost(traffic)
		stale := make(chan error, 1)
		go func() { _, err := h.Connections(t.Context()); stale <- err }()
		<-entered
		if err := h.CloseConnection(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		close(release)
		if err := <-stale; err != errCanceled {
			t.Fatalf("stale flight returned %v", err)
		}
		list, err := h.Connections(t.Context())
		if err != nil || len(list) != 1 || list[0].ID != second.ID.String() {
			t.Fatalf("replacement snapshot: %+v, %v", list, err)
		}
	})
}

func TestInvalidationDiscardsObsoleteSnapshot(t *testing.T) {
	for _, op := range []string{"close", "detach"} {
		t.Run(op, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				entered, release := make(chan struct{}), make(chan struct{})
				metadata := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 1, 1)
				traffic := &testTrafficController{read: func(call int) []*trafficcontrol.TrackerMetadata {
					if call == 1 {
						close(entered)
						<-release
					}
					return []*trafficcontrol.TrackerMetadata{metadata}
				}}
				h, _ := cacheTestHost(traffic)
				done := make(chan error, 1)
				go func() { _, err := h.Snapshot(t.Context()); done <- err }()
				<-entered
				if op == "detach" {
					h.detach()
				} else if err := h.CloseConnection(t.Context(), ""); err != nil {
					t.Fatal(err)
				}
				close(release)
				if err := <-done; err != errCanceled {
					t.Fatalf("obsolete snapshot returned %v", err)
				}
			})
		})
	}
}

func TestCanceledWaiterLeavesSharedSnapshotAvailable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		entered, release := make(chan struct{}), make(chan struct{})
		metadata := testConnectionMetadata(t, "11111111-2222-4333-8444-555555555555", 1, 1)
		traffic := &testTrafficController{read: func(int) []*trafficcontrol.TrackerMetadata {
			close(entered)
			<-release
			return []*trafficcontrol.TrackerMetadata{metadata}
		}}
		h, _ := cacheTestHost(traffic)
		ctx, cancel := context.WithCancel(t.Context())
		canceled := make(chan error, 1)
		go func() { _, err := h.Snapshot(ctx); canceled <- err }()
		<-entered
		waiting := make(chan error, 1)
		go func() { _, err := h.Connections(t.Context()); waiting <- err }()
		synctest.Wait()
		cancel()
		if err := <-canceled; err != errCanceled {
			t.Fatalf("caller cancellation: %v", err)
		}
		close(release)
		if err := <-waiting; err != nil || traffic.reads != 1 {
			t.Fatalf("shared snapshot lost: reads=%d, err=%v", traffic.reads, err)
		}
	})
}

func TestConnectionsRetryAfterSharedTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		traffic := &testTrafficController{read: func(call int) []*trafficcontrol.TrackerMetadata {
			if call == 1 {
				time.Sleep(4 * time.Second)
			}
			return nil
		}}
		h, _ := cacheTestHost(traffic)
		done := make(chan error, 2)
		for range cap(done) {
			go func() { _, err := h.Connections(t.Context()); done <- err }()
		}
		if err := <-done; err == nil {
			t.Fatal("shared timeout was lost")
		}
		if err := <-done; err == nil {
			t.Fatal("shared timeout was lost for second waiter")
		}
		traffic.upload = 27
		if snapshot, err := h.Snapshot(t.Context()); err != nil || snapshot.TotalUp != 27 || traffic.reads != 2 {
			t.Fatalf("retry after timeout: snapshot=%+v reads=%d err=%v", snapshot, traffic.reads, err)
		}
	})
}

func TestLateCloseDoesNotInvalidateReplacementInstance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		oldTraffic := &testTrafficController{closeAll: func() { <-release }}
		h, old := cacheTestHost(oldTraffic)
		closed := make(chan error, 1)
		go func() { closed <- h.CloseConnection(t.Context(), "") }()
		synctest.Wait()
		h.detach()
		newTraffic := &testTrafficController{}
		replacement := &instance{traffic: newTraffic, started: time.Now(), ruleLookup: map[adapter.Rule]compile.RuleMeta{}}
		h.current = replacement
		close(release)
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
		if h.current != replacement || old == replacement {
			t.Fatal("late close changed the replacement instance")
		}
		if _, err := h.Connections(t.Context()); err != nil || newTraffic.reads != 1 {
			t.Fatalf("replacement cache invalidated: reads=%d, err=%v", newTraffic.reads, err)
		}
	})
}
