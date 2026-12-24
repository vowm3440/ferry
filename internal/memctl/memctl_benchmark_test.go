package memctl

import (
	"testing"
	"time"
)

type benchmarkActivity struct {
	connections int
	up, down    int64
}

var benchmarkActivitySink bool

func (a *benchmarkActivity) ConnectionsLen() int   { return a.connections }
func (a *benchmarkActivity) Total() (int64, int64) { return a.up, a.down }

func BenchmarkActivitySampling(b *testing.B) {
	for _, active := range []bool{false, true} {
		name := "idle"
		if active {
			name = "active"
		}
		b.Run(name, func(b *testing.B) {
			source := &benchmarkActivity{}
			if active {
				source.connections = 1
			}
			reclaimer := &reclaimer{activity: source, hasCounters: true}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				reclaimer.activitySampleAt(time.Now(), defaultTrimInterval)
			}
		})
	}
}

func BenchmarkActivitySamplingBaselineComparison(b *testing.B) {
	source := &benchmarkActivity{connections: 1}
	active := func() bool { return source.ConnectionsLen() > 0 }
	fixedNow := time.Unix(1_800_000_000, 0)
	b.Run("baseline-direct-check", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			benchmarkActivitySink = active()
		}
	})
	b.Run("policy-sample", func(b *testing.B) {
		r := &reclaimer{active: active, runtimeActive: true}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			benchmarkActivitySink, _ = r.activitySampleAt(fixedNow, defaultTrimInterval)
		}
	})
}
