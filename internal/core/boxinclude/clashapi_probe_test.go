package boxinclude

import (
	"context"
	"errors"
	"testing"

	"ferry/internal/safefetch"
)

func TestProbeURLTestRejectsPrivateTargets(t *testing.T) {
	for _, target := range []string{"http://127.0.0.1/", "https://10.0.0.1/"} {
		if _, err := ProbeURLTest(context.Background(), ProbeResolvers{}, nil, target); !errors.Is(err, safefetch.ErrPolicy) {
			t.Fatalf("ProbeURLTest(%q) error = %v, want policy rejection", target, err)
		}
	}
}
