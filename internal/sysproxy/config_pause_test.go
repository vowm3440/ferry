package sysproxy

import "testing"

func TestOwnedConfigSuspendUndoPreservesConcurrentForeignChanges(t *testing.T) {
	for _, foreign := range []bool{false, true} {
		previous := Config{Enabled: 1, Server: "prior:8000", Present: 3}
		r := &memoryRegistry{value: previous}
		m := New(r, &memoryJournal{})
		if err := m.Enable(7890); err != nil {
			t.Fatal(err)
		}
		managed := r.value
		suspender, ok := any(m).(interface{ SuspendOwned() (func() error, error) })
		if !ok {
			t.Fatal("missing ownership-aware temporary suspension")
		}
		undo, err := suspender.SuspendOwned()
		if err != nil || undo == nil || r.value != previous {
			t.Fatalf("suspend: %v", err)
		}
		if foreign {
			r.value.Server = "other:8001"
		}
		expected := managed
		if foreign {
			expected = r.value
		}
		if err = undo(); err != nil || r.value != expected {
			t.Fatalf("incorrect proxy rollback: %+v, %v", r.value, err)
		}
	}
}

func TestExplicitDisableInvalidatesConfigRollback(t *testing.T) {
	reg := &memoryRegistry{}
	manager := New(reg, &memoryJournal{})
	if err := manager.Enable(7890); err != nil {
		t.Fatal(err)
	}
	undo, err := manager.SuspendOwned()
	if err != nil || undo == nil {
		t.Fatal("failed to pause owned proxy", err)
	}
	if err = manager.Disable(); err != nil {
		t.Fatal(err)
	}
	if err = undo(); err != nil {
		t.Fatal(err)
	}
	if reg.value.Enabled != 0 {
		t.Fatal("rollback re-enabled proxy after an explicit disable")
	}
}
