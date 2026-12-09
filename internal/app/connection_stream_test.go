package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"ferry/internal/telemetry"
)

func TestDesktopNegotiatesConnectionStreamV2(t *testing.T) {
	s := NewSession(&inspectedRemote{})
	if slices.Contains(s.System().Capabilities(context.Background()), "telemetry.stream.v2") {
		t.Fatal("advertised a stream without desktop demand gating")
	}
	s.EnableTelemetryDemandGate()
	if !slices.Contains(s.System().Capabilities(context.Background()), "telemetry.stream.v2") {
		t.Fatal("desktop inspector did not advertise its acknowledged stream")
	}
}

func streamFixture(t *testing.T) (*Session, *inspectedRemote, ViewDemand) {
	t.Helper()
	r := &inspectedRemote{}
	s := NewSession(r)
	s.EnableTelemetryDemandGate()
	s.SetTelemetryWindow(1, true)
	intent := ViewDemand{Lease: s.BeginTelemetryDocument(1), Revision: 1, Page: "conns", ConnsActive: true}
	if err := s.Window().SetViewDemand(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	return s, r, intent
}

func openConnections(t *testing.T, s *Session, intent ViewDemand) StreamBaseline {
	t.Helper()
	base, err := s.Connections().OpenStream(t.Context(), intent.Lease, intent.Revision)
	if err != nil || base.Lease != intent.Lease || base.Revision != intent.Revision || base.Epoch == 0 || base.Seq != 0 {
		t.Fatalf("invalid authoritative baseline: %+v, %v", base, err)
	}
	return base
}

func recordFrames(s *Session) *[]StreamFrame {
	var frames []StreamFrame
	s.SetEmitter(func(name string, value any) {
		if name == "connections:frame" {
			frames = append(frames, value.(StreamFrame))
		}
	})
	return &frames
}

func TestStreamStartsWithExplicitEmptyBaselineAndReady(t *testing.T) {
	s, r, intent := streamFixture(t)
	frames := recordFrames(s)
	base := openConnections(t, s, intent)
	wire, _ := json.Marshal(base)
	if !bytes.Contains(wire, []byte(`"items":[]`)) {
		t.Fatalf("empty baseline must be authoritative: %s", wire)
	}
	r.connections = []telemetry.Connection{{ID: "a", Up: 2, Down: 9, Chain: []string{"proxy"}}}
	s.pollConnections(t.Context())
	if len(*frames) != 0 {
		t.Fatal("delta before baseline installation")
	}
	if err := s.Connections().AckStream(t.Context(), base.StreamCursor); err != nil {
		t.Fatal(err)
	}
	s.pollConnections(t.Context())
	if len(*frames) != 1 || (*frames)[0].Seq != 1 || len((*frames)[0].Upsert) != 1 {
		t.Fatal("first ordered delta missing", *frames)
	}
	slot := (*frames)[0].Upsert[0].Slot
	oldWire, _ := json.Marshal((*frames)[0])
	r.connections[0].Up = 8
	r.connections[0].Chain[0] = "changed"
	s.pollConnections(t.Context())
	retryWire, _ := json.Marshal((*frames)[1])
	if !bytes.Equal(oldWire, retryWire) {
		t.Fatalf("unacked frame mutated %s vs %s", oldWire, retryWire)
	}
	if err := s.Connections().AckStream(t.Context(), (*frames)[0].StreamCursor); err != nil {
		t.Fatal(err)
	}
	s.pollConnections(t.Context())
	meta := (*frames)[2]
	if meta.Seq != 2 || len(meta.Upsert) != 1 || meta.Upsert[0].Slot != slot || meta.Upsert[0].Chain[0] != "changed" {
		t.Fatalf("metadata not replaced in existing slot: %+v", meta)
	}
	if err := s.Connections().AckStream(t.Context(), meta.StreamCursor); err != nil {
		t.Fatal(err)
	}
	r.connections[0].Down = 17
	_, _ = s.Connections().Snapshot(t.Context()) // Rule creation and manual snapshots must not advance the stream.
	s.pollConnections(t.Context())
	patch := (*frames)[3]
	if patch.Seq != 3 || len(patch.Upsert) != 0 || len(patch.Counters) != 1 || patch.Counters[0] != [3]int64{int64(slot), 8, 17} {
		t.Fatal("counter-only change was lost or sent metadata", patch)
	}
	_ = s.Connections().AckStream(t.Context(), patch.StreamCursor)
	s.pollConnections(t.Context())
	idle := (*frames)[4]
	if !idle.Settled || idle.SampleMS < 1 {
		t.Fatal("idle transition lacks sampling interval", idle)
	}
	s.pollConnections(t.Context())
	if (*frames)[5].Seq != idle.Seq {
		t.Fatal("lost settled frame was not retransmitted")
	}
	_ = s.Connections().AckStream(t.Context(), idle.StreamCursor)
	s.pollConnections(t.Context())
	if len(*frames) != 6 {
		t.Fatal("acknowledged idle stream kept emitting", *frames)
	}
	r.connections = nil
	s.pollConnections(t.Context())
	remove := (*frames)[6]
	if !slices.Equal(remove.Removed, []uint64{slot}) {
		t.Fatal("removed slot", remove)
	}
	_ = s.Connections().AckStream(t.Context(), remove.StreamCursor)
	r.connections = []telemetry.Connection{{ID: "b"}}
	s.pollConnections(t.Context())
	if (*frames)[7].Upsert[0].Slot <= slot {
		t.Fatal("retired slot was reused")
	}
}

func TestStaleDocumentAndRevisionCannotReopenStream(t *testing.T) {
	s, _, intent := streamFixture(t)
	first := openConnections(t, s, intent)
	intent.Revision++
	intent.ConnsActive = false
	if err := s.Window().SetViewDemand(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	if err := s.Window().SetViewDemand(t.Context(), intent); err != nil {
		t.Fatal("idempotent retry", err)
	}
	stale := intent
	stale.Revision--
	stale.ConnsActive = true
	if err := s.Window().SetViewDemand(t.Context(), stale); err == nil {
		t.Fatal("reordered demand accepted")
	}
	if err := s.Connections().AckStream(t.Context(), first.StreamCursor); err == nil {
		t.Fatal("ACK after pause")
	}
	if _, err := s.Connections().OpenStream(t.Context(), intent.Lease, intent.Revision); err == nil {
		t.Fatal("opened paused stream")
	}
	s.SetTelemetryWindow(1, false)
	intent.Revision++
	intent.ConnsActive = true
	if err := s.Window().SetViewDemand(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Connections().OpenStream(t.Context(), intent.Lease, intent.Revision); err == nil {
		t.Fatal("opened hidden stream")
	}
	var resumes []any
	s.SetEmitter(func(name string, payload any) {
		if name == "telemetry:resume" {
			resumes = append(resumes, payload)
		}
	})
	s.SetTelemetryWindow(1, true)
	if len(resumes) != 1 || resumes[0] != intent.Lease {
		t.Fatalf("resume did not wake current document: %v", resumes)
	}
	s.SetTelemetryWindow(2, true)
	if lease := s.BeginTelemetryDocument(1); lease != "" {
		t.Fatal("issued lease to closed window")
	}
	next := s.BeginTelemetryDocument(2)
	if next == "" || next == intent.Lease {
		t.Fatal("recreated document lacks independent lease")
	}
	if err := s.Window().SetViewDemand(t.Context(), intent); err == nil {
		t.Fatal("closed document reclaimed demand")
	}
	intent.Lease = next
	intent.Revision = 1
	if err := s.Window().SetViewDemand(t.Context(), intent); err != nil {
		t.Fatal(err)
	}
	second := openConnections(t, s, intent)
	if second.Epoch <= first.Epoch {
		t.Fatal("reused stream epoch")
	}
	reload := s.BeginTelemetryDocument(2)
	if reload == next || reload == "" {
		t.Fatal("reload reused document lease")
	}
	if err := s.Connections().AckStream(t.Context(), second.StreamCursor); err == nil {
		t.Fatal("old document installed baseline after reload")
	}
}

type blockedStreamRemote struct {
	inspectedRemote
	read chan chan []telemetry.Connection
}

func (r *blockedStreamRemote) Connections(ctx context.Context) ([]telemetry.Connection, error) {
	result := make(chan []telemetry.Connection, 1)
	select {
	case r.read <- result:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case data := <-result:
		return data, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestStaleConnectionIOCannotPublishIntoNewEpoch(t *testing.T) {
	s, _, intent := streamFixture(t)
	r := &blockedStreamRemote{read: make(chan chan []telemetry.Connection)}
	s.remote = r
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	opened := make(chan error, 1)
	go func() { _, err := s.Connections().OpenStream(ctx, intent.Lease, 1); opened <- err }()
	read := <-r.read
	intent.Revision++
	_ = s.Window().SetViewDemand(ctx, intent)
	read <- []telemetry.Connection{{ID: "obsolete"}}
	if <-opened == nil {
		t.Fatal("old OpenStream installed a stale baseline")
	}
	baseline := make(chan StreamBaseline, 1)
	go func() { b, _ := s.Connections().OpenStream(ctx, intent.Lease, 2); baseline <- b }()
	(<-r.read) <- nil
	base := <-baseline
	_ = s.Connections().AckStream(ctx, base.StreamCursor)
	frames := recordFrames(s)
	polled := make(chan struct{})
	go func() { s.pollConnections(ctx); close(polled) }()
	read = <-r.read
	s.InvalidateConnectionStream()
	read <- []telemetry.Connection{{ID: "old-core"}}
	<-polled
	if len(*frames) != 0 {
		t.Fatal("core invalidation published stale I/O", *frames)
	}
}

func TestTwoHundredCounterPatchesStayBelowEightKiB(t *testing.T) {
	s, r, intent := streamFixture(t)
	for n := 0; n < 200; n++ {
		r.connections = append(r.connections, telemetry.Connection{ID: fmt.Sprintf("37330aee-f6b6-459f-a42c-%012d", n), Host: "service.example", ProcessPath: "C:/Program Files/App/app.exe", Up: 9876543, Down: 123456789})
	}
	base := openConnections(t, s, intent)
	_ = s.Connections().AckStream(t.Context(), base.StreamCursor)
	for n := range r.connections {
		r.connections[n].Up += 1024
		r.connections[n].Down += 32768
	}
	frames := recordFrames(s)
	s.pollConnections(t.Context())
	if len(*frames) != 1 || len((*frames)[0].Counters) != 200 {
		t.Fatal("missing sampled counters")
	}
	wire, _ := json.Marshal((*frames)[0])
	if len(wire) >= 8192 || bytes.Contains(wire, []byte("37330aee")) {
		t.Fatalf("counter frame %d bytes carried metadata", len(wire))
	}
	t.Logf("200 absolute counter patches: %d bytes", len(wire))
}

func TestDuplicateOpenCannotDisplaceReadyOrReopenRetiredStream(t *testing.T) {
	s, r, intent := streamFixture(t)
	baseline := openConnections(t, s, intent)
	if err := s.Connections().AckStream(t.Context(), baseline.StreamCursor); err != nil {
		t.Fatal(err)
	}
	// A duplicated transport request may arrive after the original Ready.
	_, _ = s.Connections().OpenStream(t.Context(), intent.Lease, intent.Revision)
	frames := recordFrames(s)
	r.connections = []telemetry.Connection{{ID: "still-live"}}
	s.pollConnections(t.Context())
	if len(*frames) != 1 || (*frames)[0].Epoch != baseline.Epoch {
		t.Fatal("duplicate Open displaced the installed epoch")
	}
	s.InvalidateConnectionStream()
	if _, err := s.Connections().OpenStream(t.Context(), intent.Lease, intent.Revision); err == nil {
		t.Fatal("old intent reopened an epoch after core replacement")
	}
}

type cancelledStreamRead struct {
	inspectedRemote
	cancel context.CancelFunc
}

func (r *cancelledStreamRead) Connections(context.Context) ([]telemetry.Connection, error) {
	r.cancel()
	return []telemetry.Connection{{ID: "cancelled-read"}}, nil
}

func TestCanceledReadsNeverInstallOrPublish(t *testing.T) {
	s, r, intent := streamFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.remote = &cancelledStreamRead{cancel: cancel}
	if _, err := s.Connections().OpenStream(ctx, intent.Lease, intent.Revision); err == nil {
		t.Fatal("abandoned Open installed a baseline")
	}
	s.remote = r
	intent.Revision++
	_ = s.Window().SetViewDemand(t.Context(), intent)
	baseline := openConnections(t, s, intent)
	_ = s.Connections().AckStream(t.Context(), baseline.StreamCursor)
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	s.remote = &cancelledStreamRead{cancel: cancel}
	frames := recordFrames(s)
	s.pollConnections(ctx)
	if len(*frames) != 0 {
		t.Fatal("abandoned poll emitted into the window")
	}
}

func TestCoreInvalidationWakesPreviouslyOpenedDocument(t *testing.T) {
	s, _, intent := streamFixture(t)
	base := openConnections(t, s, intent)
	_ = s.Connections().AckStream(t.Context(), base.StreamCursor)
	var resumed string
	s.SetEmitter(func(name string, data any) {
		if name == "telemetry:resume" {
			resumed = data.(string)
		}
	})
	// A foreground Core.Status read may already have delivered the same core
	// identity before the desktop worker discovers the replacement.
	s.InvalidateConnectionStream()
	if resumed != intent.Lease {
		t.Fatal("no explicit wakeup after retiring a stream for an already-observed core")
	}
}

func TestFrameIntervalUsesLastSuccessfulBackendObservation(t *testing.T) {
	at := time.Unix(100, 0)
	s := &connectionStream{}
	c := []telemetry.Connection{{ID: "live", Down: 10}}
	s.baseline(c, at)
	c[0].Down = 50
	if f := s.sample(c, at.Add(2350*time.Millisecond)); f.SampleMS != 2350 {
		t.Fatalf("backend interval %dms, want 2350ms", f.SampleMS)
	}
	s.sample(c, at.Add(4*time.Second))
	s.sample(c, at.Add(10*time.Second)) // confirmed quiet; no frame sent
	c[0].Down = 150
	if f := s.sample(c, at.Add(11700*time.Millisecond)); f.SampleMS != 1700 {
		t.Fatalf("traffic resumed over %dms, want last observed 1700ms", f.SampleMS)
	}
}
