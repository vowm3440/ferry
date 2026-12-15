package xraybridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"ferry/internal/spec"
	"ferry/internal/xraypin"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestVerifyBinaryEnforcesSHA256AndRejectsUnsafePaths(t *testing.T) {
	if _, err := xraypin.VerifyBinary(`\\evil\share\xray.exe`, strings.Repeat("a", 64)); err == nil {
		t.Fatal("expected UNC path rejection")
	}
	if _, err := xraypin.VerifyBinary(`relative\xray.exe`, strings.Repeat("a", 64)); err == nil {
		t.Fatal("expected relative path rejection")
	}
	dir := t.TempDir()
	name := "xray"
	if runtime.GOOS == "windows" {
		name = "xray.exe"
	}
	filePath := filepath.Join(dir, name)
	payload := []byte("fake-xray-binary-content-v080")
	if err := os.WriteFile(filePath, payload, 0o600); err != nil {
		t.Fatalf("write temp binary: %v", err)
	}
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	info, err := xraypin.InspectBinary(filePath)
	if err != nil || !info.Exists || info.SHA256 != wantHash || info.Size != int64(len(payload)) {
		t.Fatalf("InspectBinary failed: info=%+v err=%v", info, err)
	}
	wantPath := filePath
	if canonical, err := filepath.EvalSymlinks(filePath); err == nil {
		wantPath = canonical
	}
	verified, err := xraypin.VerifyBinary(filePath, strings.ToUpper(wantHash))
	if err != nil || !strings.EqualFold(verified, wantPath) {
		t.Fatalf("VerifyBinary should accept matching hash: path=%q want=%q err=%v", verified, wantPath, err)
	}
	wrongHash := strings.Repeat("0", 64)
	if _, err := xraypin.VerifyBinary(filePath, wrongHash); err == nil {
		t.Fatal("expected mismatch SHA-256 rejection")
	}
}

func TestBuildConfigTranslatesVLESSXHTTPRealityAndEncryption(t *testing.T) {
	node := spec.Node{
		ID:  "n-xhttp",
		Tag: "XHTTP-Reality",
		Outbound: json.RawMessage(`{
			"type":"vless",
			"server":"cdn.example.com",
			"server_port":443,
			"uuid":"11111111-1111-1111-1111-111111111111",
			"encryption":"mlkem768x25519plus.native.0rtt.demo",
			"tls":{
				"enabled":true,
				"server_name":"www.microsoft.com",
				"utls":{"enabled":true,"fingerprint":"chrome"},
				"reality":{"enabled":true,"public_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","short_id":"1a2b"}
			},
			"transport":{
				"type":"xhttp",
				"path":"/xhttp",
				"host":"edge.example.com",
				"mode":"packet-up",
				"no_grpc_header":true
			}
		}`),
	}
	ep := Endpoint{NodeID: node.ID, Port: 41234, Username: "u-secret", Password: "p-secret"}
	s := spec.Default()
	s.Nodes = []spec.Node{node}
	parsed, err := s.ValidateAndParse()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := BuildConfig(parsed.Nodes, []Endpoint{ep})
	if err != nil {
		t.Fatalf("BuildConfig failed: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("unmarshal xray cfg: %v", err)
	}
	text := string(raw)
	for _, needle := range []string{
		`"listen":"127.0.0.1"`,
		`"port":41234`,
		`"user":"u-secret"`,
		`"pass":"p-secret"`,
		`"network":"xhttp"`,
		`"mode":"packet-up"`,
		`"noGRPCHeader":true`,
		`"security":"reality"`,
		`"encryption":"mlkem768x25519plus.native.0rtt.demo"`,
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("expected %s in xray config:\n%s", needle, text)
		}
	}
}
