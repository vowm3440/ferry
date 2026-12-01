package netmon

import "testing"

func TestSelectBestPhysicalIfIndexPrefersLowestDefaultRouteMetric(t *testing.T) {
	candidates := []physicalRouteCandidate{
		{IfIndex: 12, EffectiveMetric: 55, HasDefaultRoute: true},
		{IfIndex: 7, EffectiveMetric: 25, HasDefaultRoute: true},
		{IfIndex: 3, EffectiveMetric: 5, HasDefaultRoute: false},
	}
	if got := selectBestPhysicalIfIndex(candidates); got != 7 {
		t.Fatalf("expected ifIndex 7, got %d", got)
	}
}
