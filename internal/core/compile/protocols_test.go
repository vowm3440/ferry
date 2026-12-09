package compile

import (
	"context"
	"encoding/base64"
	"testing"

	"ferry/internal/convert"
	include "ferry/internal/core/boxinclude"
	"ferry/internal/spec"
	box "github.com/sagernet/sing-box"
)

const protocolUUID = "11111111-2222-4333-8444-555555555555"
const syntheticReality = "vless://" + protocolUUID + "@192.0.2.15:443?security=reality&flow=xtls-rprx-vision&sni=edge.example.invalid&fp=chrome&pbk=AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8&sid=01020304&type=tcp"

func TestImportedProtocolsConstructWithRealCore(t *testing.T) {
	vmess := `{"v":"2","add":"edge.example.invalid","port":"443","id":"` + protocolUUID + `","aid":"0","net":"ws","path":"/ws","tls":"tls"}`
	for name, link := range map[string]string{
		"vmess":  "vmess://" + base64.StdEncoding.EncodeToString([]byte(vmess)),
		"vless":  "vless://" + protocolUUID + "@edge.example.invalid:443?security=tls&type=grpc&serviceName=test",
		"anytls": "anytls://synthetic@edge.example.invalid:443",
	} {
		t.Run(name, func(t *testing.T) {
			if err := constructImportedProtocol(t, link); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func constructImportedProtocol(t *testing.T, link string) error {
	t.Helper()
	parsed, err := convert.ParseText(link)
	if err != nil || len(parsed.Nodes) != 1 {
		t.Fatal("synthetic fixture parse failed", err)
	}
	config := spec.Default()
	config.Nodes = parsed.Nodes
	options, err := Compile(config)
	if err != nil {
		t.Fatal(err)
	}
	instance, err := box.New(box.Options{Options: options, Context: include.Context(context.Background())})
	if err != nil {
		return err
	}
	if err := instance.Close(); err != nil {
		t.Fatal(err)
	}
	return nil
}
