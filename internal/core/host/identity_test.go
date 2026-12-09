package host

import (
	"encoding/json"
	"testing"
	"time"

	"ferry/internal/spec"
)

func TestCoreInstanceIdentityChangesOnSuccessfulReplacement(t *testing.T) {
	h := New()
	run := &instance{started: time.Now()}
	h.attachRunning(run, spec.Default())
	read := func(count int) string {
		t.Helper()
		raw, err := json.Marshal(h.Status())
		if err != nil {
			t.Fatal(err)
		}
		var state struct {
			ID    string `json:"coreInstanceId"`
			Count *int   `json:"restartCount"`
		}
		if err := json.Unmarshal(raw, &state); err != nil {
			t.Fatal(err)
		}
		if state.ID == "" || state.Count == nil || *state.Count != count {
			t.Fatalf("missing instance identity or explicit restart count %d in %s", count, raw)
		}
		return state.ID
	}
	first := read(0)
	if read(0) != first {
		t.Fatal("status polling changed instance identity")
	}
	h.detach()
	h.attachRunning(&instance{started: time.Now()}, spec.Default())
	if read(1) == first {
		t.Fatal("replacement reused the previous instance identity")
	}
}
