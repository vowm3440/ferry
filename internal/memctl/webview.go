package memctl

import "strings"

// ProcessEntry includes the creation FILETIME from the same system-wide snapshot as the parent PID.
type ProcessEntry struct {
	PID       uint32
	ParentPID uint32
	ExeFile   string
	Created   int64
}

const webViewExe = "msedgewebview2.exe"

// CollectWebViewDescendantPIDs is a topology-only inspection helper. Mutation also verifies live handles.
func CollectWebViewDescendantPIDs(rootPID uint32, entries []ProcessEntry) []uint32 {
	var result []uint32
	walkWebViews(ProcessEntry{PID: rootPID}, entries, func(child ProcessEntry) bool {
		result = append(result, child.PID)
		return true
	})
	return result
}

func walkWebViews(root ProcessEntry, entries []ProcessEntry, visit func(ProcessEntry) bool) {
	if root.PID == 0 {
		return
	}
	children := make(map[uint32][]ProcessEntry)
	for _, entry := range entries {
		if entry.PID != 0 && strings.EqualFold(entry.ExeFile, webViewExe) {
			children[entry.ParentPID] = append(children[entry.ParentPID], entry)
		}
	}
	seen := map[uint32]bool{root.PID: true}
	queue := []ProcessEntry{root}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range children[parent.PID] {
			if seen[child.PID] || parent.Created > 0 && child.Created <= parent.Created {
				continue
			}
			seen[child.PID] = true
			if visit(child) {
				queue = append(queue, child)
			}
		}
	}
}

type powerState struct{ Version, ControlMask, StateMask uint32 }

type webViewProcess interface {
	identity() (ProcessEntry, bool)
	trim()
	readPower() (powerState, bool)
	writePower(powerState) bool
	exited() bool
	close()
}

type processInventory interface {
	tree() (ProcessEntry, []ProcessEntry)
	open(pid uint32, power bool) webViewProcess
}

type changedProcess struct {
	process  webViewProcess
	original powerState
}

// The window controller serializes Trim, EnableEco and Restore. A changed process retains its
// verified kernel handle until recovery, even if its parent exits or a newer window is created.
type webViewTree struct {
	os      processInventory
	changed map[uint32]changedProcess
}

func (t *webViewTree) visit(power bool, eligible func() bool, change func(webViewProcess, uint32) bool) {
	root, entries := t.os.tree()
	if root.Created <= 0 {
		return
	}
	walkWebViews(root, entries, func(child ProcessEntry) bool {
		if !eligible() {
			return false
		}
		proc := t.os.open(child.PID, power)
		if proc == nil {
			return false
		}
		live, ok := proc.identity()
		ok = ok && live.PID == child.PID && live.ParentPID == child.ParentPID && live.Created == child.Created && strings.EqualFold(live.ExeFile, webViewExe)
		if !ok || !eligible() || !change(proc, child.PID) {
			proc.close()
		}
		return ok
	})
}

func (t *webViewTree) Trim(eligible func() bool) {
	t.visit(false, eligible, func(p webViewProcess, _ uint32) bool { p.trim(); return false })
}

func (t *webViewTree) EnableEco(eligible func() bool) {
	if t.changed == nil {
		t.changed = make(map[uint32]changedProcess)
	}
	t.visit(true, eligible, func(p webViewProcess, pid uint32) bool {
		if _, exists := t.changed[pid]; exists {
			return false
		}
		prev, ok := p.readPower()
		if !ok {
			return false
		}
		next := prev
		next.ControlMask |= 1
		next.StateMask |= 1
		if next == prev || !eligible() || !p.writePower(next) {
			return false
		}
		t.changed[pid] = changedProcess{p, prev}
		return true
	})
}

// Restore returns whether a transient OS failure needs retrying. Preserve other power controls
// if the process has changed them since Ferry set its execution-speed bit.
func (t *webViewTree) Restore() bool {
	for pid, change := range t.changed {
		p := change.process
		if !p.exited() {
			current, ok := p.readPower()
			if !ok {
				continue
			}
			next := current
			next.ControlMask = current.ControlMask&^1 | change.original.ControlMask&1
			next.StateMask = current.StateMask&^1 | change.original.StateMask&1
			if current != next && !p.writePower(next) {
				continue
			}
		}
		p.close()
		delete(t.changed, pid)
	}
	return len(t.changed) != 0
}
