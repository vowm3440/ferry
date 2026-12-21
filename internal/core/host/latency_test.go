package host

import (
	"context"
	"testing"
	"time"
)

func TestLatencyProbeOutlastsControlTimeout(t *testing.T) {
	var budget time.Duration
	h := New()
	h.current = &instance{nodes: map[string]bool{"slow": true}, probeLatency: func(ctx context.Context, _ string) (uint16, error) {
		deadline, _ := ctx.Deadline()
		budget = time.Until(deadline)
		time.Sleep(3500 * time.Millisecond)
		return 3400, nil
	}}
	delays, err := h.LatencyTest(context.Background(), []string{"slow"})
	if err != nil || delays["slow"] != 3400 {
		t.Fatalf("slow but working node must report its delay: %v %v", delays, err)
	}
	if budget <= 3*time.Second || budget > latencyProbeMs*time.Millisecond {
		t.Fatalf("probe budget was %v, want 3s < budget <= %dms", budget, latencyProbeMs)
	}
}
