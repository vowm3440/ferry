//go:build with_quic

package compile

import "testing"

func TestImportedQUICProtocolsConstructWithRealCore(t *testing.T) {
	for name, link := range map[string]string{
		"hysteria2": "hysteria2://synthetic@edge.example.invalid:443",
		"tuic":      "tuic://" + protocolUUID + ":synthetic@edge.example.invalid:443",
	} {
		t.Run(name, func(t *testing.T) {
			if err := constructImportedProtocol(t, link); err != nil {
				t.Fatal(err)
			}
		})
	}
}
