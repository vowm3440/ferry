package host

import (
	"context"
	"testing"

	"ferry/internal/spec"
)

func TestNEWP11OrderedFallbackFailoverAndHysteresisRecovery(t *testing.T) {
	health := map[string]bool{"n1": true, "n2": true, "n3": true}
	selected := "n1"
	switches := []string{}

	probe := func(_ context.Context, member, _ string) bool { return health[member] }
	pick := func(_ context.Context, groupID, member string) error {
		if groupID != "g-fb" {
			t.Fatalf("unexpected groupID %q", groupID)
		}
		selected = member
		switches = append(switches, member)
		return nil
	}

	ctrl := newFallbackState(spec.Group{
		ID:       "g-fb",
		Type:     "fallback",
		Members:  []string{"n1", "n2", "n3"},
		Interval: "1m",
	})
	ctx := context.Background()

	// Healthy primary stays on n1.
	ctrl.step(ctx, probe, pick)
	if selected != "n1" || len(switches) != 0 {
		t.Fatalf("healthy primary should not switch: selected=%s switches=%v", selected, switches)
	}

	// Primary fails -> must pick n2 strictly by order (never skip to n3).
	health["n1"] = false
	ctrl.step(ctx, probe, pick)
	if selected != "n2" {
		t.Fatalf("expected ordered failover to n2, got %s", selected)
	}

	// Primary recovers once -> hysteresis holds n2 to prevent flapping.
	health["n1"] = true
	ctrl.step(ctx, probe, pick)
	if selected != "n2" {
		t.Fatalf("expected hysteresis to wait for 2 consecutive healthy probes, switched early to %s", selected)
	}

	// Primary healthy on 2nd consecutive check -> cleanly recovers to n1.
	ctrl.step(ctx, probe, pick)
	if selected != "n1" {
		t.Fatalf("expected recovery back to n1 after 2nd healthy probe, got %s", selected)
	}

	// Both n1 and n2 fail -> skips directly to n3.
	health["n1"] = false
	health["n2"] = false
	ctrl.step(ctx, probe, pick)
	if selected != "n3" {
		t.Fatalf("expected failover to n3 when n1 & n2 fail, got %s", selected)
	}

	// All members fail -> stays on n3 without thrashing.
	health["n3"] = false
	before := len(switches)
	ctrl.step(ctx, probe, pick)
	if selected != "n3" || len(switches) != before {
		t.Fatalf("when all fail, should keep n3 without extra switch: selected=%s switches=%v", selected, switches)
	}
}

func TestV060StickyFallbackStaysOnHealthyBackupUntilFailure(t *testing.T) {
	health := map[string]bool{"n1": true, "n2": true, "n3": true}
	selected := "n1"
	probe := func(_ context.Context, member, _ string) bool { return health[member] }
	pick := func(_ context.Context, _, member string) error {
		selected = member
		return nil
	}

	ctrl := newFallbackState(spec.Group{
		ID:             "g-sticky",
		Type:           "fallback",
		Members:        []string{"n1", "n2", "n3"},
		StickyFallback: true,
	})
	ctx := context.Background()

	// Primary fails -> fails over to n2.
	health["n1"] = false
	ctrl.step(ctx, probe, pick)
	if selected != "n2" {
		t.Fatalf("expected failover to n2, got %s", selected)
	}

	// Primary recovers -> sticky mode stays on healthy n2 across multiple ticks.
	health["n1"] = true
	for range 3 {
		ctrl.step(ctx, probe, pick)
	}
	if selected != "n2" {
		t.Fatalf("sticky fallback must stay on healthy n2, switched to %s", selected)
	}

	// Active n2 fails -> selects highest-priority healthy node (n1).
	health["n2"] = false
	ctrl.step(ctx, probe, pick)
	if selected != "n1" {
		t.Fatalf("expected failover from dead n2 back to healthy n1, got %s", selected)
	}
}
