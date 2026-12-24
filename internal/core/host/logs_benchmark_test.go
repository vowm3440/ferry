package host

import (
	"fmt"
	"strings"
	"testing"

	"ferry/internal/spec"
	"ferry/internal/telemetry"
	"github.com/sagernet/sing-box/log"
)

func BenchmarkLogBufferWriteMessage(b *testing.B) {
	for _, test := range []struct {
		name    string
		message string
		secret  bool
	}{
		{name: "plain", message: "connection established to example.com"},
		{name: "redacted", message: "connection to https://user:pass@example.com token=benchmark-secret", secret: true},
		{name: "truncate", message: strings.Repeat("x", 1400)},
	} {
		b.Run(test.name, func(b *testing.B) {
			buffer := newLogBuffer()
			if test.secret {
				buffer.configure("debug", []spec.ParsedNode{{Fields: map[string]any{"token": "benchmark-secret"}}})
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				buffer.WriteMessage(log.LevelInfo, test.message)
			}
		})
	}
}

func BenchmarkLogBufferPage(b *testing.B) {
	buffer := newLogBuffer()
	for index := 0; index < telemetry.LogCapacity; index++ {
		buffer.WriteMessage(log.LevelInfo, fmt.Sprintf("benchmark log entry %d", index))
	}
	query := telemetry.LogPageRequest{Source: buffer.source, Through: buffer.seq, Limit: telemetry.LogPageSize}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := buffer.page(query); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLogBufferSecrets(b *testing.B) {
	for _, count := range []int{0, 10, 100} {
		secrets := make([]string, count)
		for i := range secrets {
			secrets[i] = fmt.Sprintf("credential-%04d", i)
		}
		for _, concurrent := range []bool{false, true} {
			b.Run(fmt.Sprintf("secrets-%d/parallel-%t", count, concurrent), func(b *testing.B) {
				buffer := newLogBuffer()
				buffer.configure("info", nil, secrets...)
				message := "connection credential-0009 credential-0099 established"
				b.ReportAllocs()
				b.ResetTimer()
				if concurrent {
					b.RunParallel(func(pb *testing.PB) {
						for pb.Next() {
							buffer.WriteMessage(log.LevelInfo, message)
						}
					})
				} else {
					for range b.N {
						buffer.WriteMessage(log.LevelInfo, message)
					}
				}
			})
		}
	}
}
