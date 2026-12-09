//go:build with_quic && !with_utls

package compile

import (
	"strings"
	"testing"
)

func TestImportedRealityRequiresUTLS(t *testing.T) {
	err := constructImportedProtocol(t, syntheticReality)
	if err == nil || !strings.Contains(err.Error(), "with_utls") {
		t.Fatalf("expected constructor to report missing uTLS for Reality, got %v", err)
	}
}
