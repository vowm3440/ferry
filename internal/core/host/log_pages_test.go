package host

import (
	"fmt"
	"testing"

	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/log"
)

func TestRingPageHasStableIncarnationAndFixedHighWater(t *testing.T) {
	r := newLogBuffer()
	q := telemetry.LogPageRequest{Limit: 200}
	empty, err := r.page(q)
	if err != nil || empty.Source == "" || empty.High != 0 || empty.Oldest != 1 || len(empty.Entries) != 0 {
		t.Fatal(empty, err)
	}
	for i := 1; i <= 5030; i++ {
		r.WriteMessage(log.LevelInfo, fmt.Sprint(i))
	}
	first, err := r.page(q)
	if err != nil || first.Source != empty.Source || first.Oldest != 31 || first.High != 5030 || first.Entries[0].Seq != 31 {
		t.Fatal("incorrect bounds", err)
	}
	r.WriteMessage(log.LevelInfo, "after cut")
	q.After, q.Through, q.Source = 5028, first.High, first.Source
	last, err := r.page(q)
	if err != nil || len(last.Entries) != 2 || last.Entries[1].Seq != 5030 || last.Oldest != 32 || last.High != 5030 {
		t.Fatal(last, err)
	}
	if _, err := newLogBuffer().page(q); err == nil {
		t.Fatal("continuation accepted by new source")
	}
}
