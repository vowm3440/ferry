package host

import (
	"testing"
	"time"
)

func TestConstantTwoSecondTrafficPreservesTimeScaleAndRate(t *testing.T) {
	h := New()
	start := time.Unix(100, 0)
	h.sampledAt = start
	if len(h.traffic.UpHistory) != 0 {
		t.Fatal("new running sample history claims elapsed time")
	}
	for sec := 2; sec <= 68; sec += 2 {
		h.updateTrafficAt(connectionSnapshot{UploadTotal: int64(sec) * 100, DownloadTotal: int64(sec) * 25}, start.Add(time.Duration(sec)*time.Second))
		if len(h.traffic.UpHistory) != min(60, sec) {
			t.Fatalf("after %ds graph spans %d", sec, len(h.traffic.UpHistory))
		}
		for i, v := range h.traffic.UpHistory {
			if v != 100 || h.traffic.DownHistory[i] != 25 {
				t.Fatalf("manufactured trough at bin %d: %v", i, h.traffic)
			}
		}
	}
	h.updateTrafficAt(connectionSnapshot{UploadTotal: 10000, DownloadTotal: 3000}, start.Add(time.Hour))
	if len(h.traffic.UpHistory) != 0 {
		t.Fatal("long suspension fabricated recent seconds")
	}
	h.updateTrafficAt(connectionSnapshot{UploadTotal: 10200, DownloadTotal: 3050}, start.Add(time.Hour+2*time.Second))
	if len(h.traffic.UpHistory) != 2 || h.traffic.Up != 100 || h.traffic.Down != 25 {
		t.Fatal("resume lost new baseline", h.traffic)
	}
}
