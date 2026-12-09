//go:build with_utls

package compile

import "testing"

func TestImportedRealityConstructsWithUTLS(t *testing.T) {
	if err := constructImportedProtocol(t, syntheticReality); err != nil {
		t.Fatal(err)
	}
}
