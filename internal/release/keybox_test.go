package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestSEC3SigningKeyEncryptDecryptAndPlaintextCompat(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EncryptSigningKey(priv, "short"); err == nil {
		t.Fatal("expected short passphrase to be rejected")
	}
	sealed, err := EncryptSigningKey(priv, "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("EncryptSigningKey failed: %v", err)
	}
	if bytes.Contains(sealed, []byte(base64.StdEncoding.EncodeToString(priv))) {
		t.Fatal("encrypted envelope must not contain plaintext private key")
	}
	if _, _, err := ParseSigningKey(sealed, ""); err == nil {
		t.Fatal("expected missing passphrase for encrypted key to fail")
	}
	if _, _, err := ParseSigningKey(sealed, "wrong-passphrase-1234"); err == nil {
		t.Fatal("expected wrong passphrase to fail authentication")
	}
	got, encrypted, err := ParseSigningKey(sealed, "correct-horse-battery-staple")
	if err != nil || !encrypted || !bytes.Equal(got, priv) {
		t.Fatalf("ParseSigningKey encrypted round-trip failed: encrypted=%v err=%v", encrypted, err)
	}

	// Plaintext base64 remains supported for backwards compatibility with encrypted=false.
	plain := []byte(base64.StdEncoding.EncodeToString(priv) + "\n")
	gotPlain, encrypted, err := ParseSigningKey(plain, "")
	if err != nil || encrypted || !bytes.Equal(gotPlain, priv) {
		t.Fatalf("ParseSigningKey plaintext compat failed: encrypted=%v err=%v", encrypted, err)
	}
}
