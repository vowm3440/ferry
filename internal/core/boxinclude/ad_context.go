package boxinclude

import (
	"context"

	"ferry/internal/telemetry"
)

type AdFilterRecorder interface {
	RecordAdBlock(telemetry.AdBlockEvent)
}

type adFilterRecorderKey struct{}

func WithAdFilterRecorder(ctx context.Context, recorder AdFilterRecorder) context.Context {
	return context.WithValue(ctx, adFilterRecorderKey{}, recorder)
}

func adFilterRecorder(ctx context.Context) AdFilterRecorder {
	recorder, _ := ctx.Value(adFilterRecorderKey{}).(AdFilterRecorder)
	return recorder
}
