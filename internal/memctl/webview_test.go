package memctl

import (
	"slices"
	"testing"
)

func TestCollectWebViewDescendantPIDs(t *testing.T) {
	entries := []ProcessEntry{
		{PID: 100, ParentPID: 1, ExeFile: "Ferry.exe"},
		{PID: 101, ParentPID: 100, ExeFile: "ferry-core.exe"},
		{PID: 102, ParentPID: 101, ExeFile: "msedgewebview2.exe"},
		{PID: 200, ParentPID: 100, ExeFile: "msedgewebview2.exe"},
		{PID: 201, ParentPID: 200, ExeFile: "MSEdgeWebView2.exe"},
		{PID: 202, ParentPID: 200, ExeFile: "msedgewebview2.exe"},
		{PID: 203, ParentPID: 202, ExeFile: "msedgewebview2.exe"},
		// Unrelated app with its own WebView2 tree must NEVER be touched.
		{PID: 500, ParentPID: 1, ExeFile: "GameViewer.exe"},
		{PID: 501, ParentPID: 500, ExeFile: "msedgewebview2.exe"},
		{PID: 502, ParentPID: 501, ExeFile: "msedgewebview2.exe"},
		// Cycle safety.
		{PID: 300, ParentPID: 301, ExeFile: "msedgewebview2.exe"},
		{PID: 301, ParentPID: 300, ExeFile: "msedgewebview2.exe"},
	}

	got := CollectWebViewDescendantPIDs(100, entries)
	slices.Sort(got)
	want := []uint32{200, 201, 202, 203}
	if !slices.Equal(got, want) {
		t.Fatalf("CollectWebViewDescendantPIDs = %v, want %v", got, want)
	}
}

type fakeProcess struct {
	entry                 ProcessEntry
	power                 powerState
	closed, trims, writes int
	dead, failRestore     bool
}

func (p *fakeProcess) identity() (ProcessEntry, bool) { return p.entry, true }
func (p *fakeProcess) close()                         { p.closed++ }
func (p *fakeProcess) exited() bool                   { return p.dead }
func (p *fakeProcess) trim()                          { p.trims++ }
func (p *fakeProcess) readPower() (powerState, bool)  { return p.power, true }
func (p *fakeProcess) writePower(v powerState) bool {
	if p.failRestore && p.writes > 0 {
		return false
	}
	p.power = v
	p.writes++
	return true
}

type fakeProcesses struct {
	entries []ProcessEntry
	actual  map[uint32]*fakeProcess
}

func (f *fakeProcesses) tree() (ProcessEntry, []ProcessEntry) { return f.entries[0], f.entries }
func (f *fakeProcesses) open(pid uint32, _ bool) webViewProcess {
	if p := f.actual[pid]; p != nil {
		return p
	}
	return nil
}

func TestWebViewMutationRequiresContinuousVerifiedIdentities(t *testing.T) {
	web := "msedgewebview2.exe"
	entries := []ProcessEntry{
		{77, 1, "Ferry.exe", 100}, {80, 77, web, 120}, {81, 80, web, 130}, {82, 77, "helper.exe", 121}, {83, 82, web, 131},
		{84, 80, web, 115}, {85, 77, web, 145}, {86, 85, web, 160}, {87, 77, web, 170}, {88, 1, web, 180},
	}
	f := &fakeProcesses{entries: entries, actual: map[uint32]*fakeProcess{}}
	for _, entry := range entries {
		f.actual[entry.PID] = &fakeProcess{entry: entry}
	}
	f.actual[85].entry.Created++ // Same parent, executable, PID; different process object.
	f.actual[87].entry.ExeFile = "replacement.exe"
	tree := webViewTree{os: f}
	tree.Trim(func() bool { return true })
	for id, p := range f.actual {
		want := 0
		if id == 80 || id == 81 {
			want = 1
		}
		if p.trims != want {
			t.Fatalf("PID %d trims %d, want %d", id, p.trims, want)
		}
	}
}

func TestEcoRestoresOnlyChangedHandlesAndKeepsOriginalPowerBits(t *testing.T) {
	entries := []ProcessEntry{{1, 0, "Ferry.exe", 100}, {2, 1, "msedgewebview2.exe", 110}, {3, 1, "msedgewebview2.exe", 120}}
	original := powerState{Version: 1, ControlMask: 4, StateMask: 4}
	changed := &fakeProcess{entry: entries[1], power: original, failRestore: true}
	alreadyEco := &fakeProcess{entry: entries[2], power: powerState{1, 5, 5}}
	f := &fakeProcesses{entries: entries, actual: map[uint32]*fakeProcess{2: changed, 3: alreadyEco}}
	tree := webViewTree{os: f}
	tree.EnableEco(func() bool { return true })
	tree.EnableEco(func() bool { return true })
	if changed.power != (powerState{1, 5, 5}) || changed.writes != 1 || alreadyEco.writes != 0 {
		t.Fatal("incorrect enable", changed, alreadyEco)
	}
	reused := &fakeProcess{entry: entries[1], power: original}
	reused.entry.Created++
	f.actual[2] = reused
	if !tree.Restore() {
		t.Fatal("transient OS failure dropped original power settings")
	}
	changed.failRestore = false
	if tree.Restore() || changed.power != original || changed.writes != 2 || reused.writes != 0 || alreadyEco.writes != 0 {
		t.Fatal("incorrect restore", changed, reused, alreadyEco)
	}
}
