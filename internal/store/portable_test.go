package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestPortableBackupSealOpenAndTamper(t *testing.T) {
	plain := []byte(`{"version":1,"secret":"top-secret-token"}`)
	sealed, err := SealPortable(plain, "strong-pass-123")
	if err != nil {
		t.Fatalf("加密失败: %v", err)
	}
	if DetectBackupFormat(sealed) != "portable" {
		t.Fatalf("未识别为 portable 格式: %q", DetectBackupFormat(sealed))
	}
	if bytes.Contains(sealed, []byte("top-secret-token")) || bytes.Contains(sealed, []byte("strong-pass-123")) {
		t.Fatal("密文包含明文载荷或口令")
	}

	got, err := OpenPortable(sealed, "strong-pass-123")
	if err != nil {
		t.Fatalf("解密失败: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("解密载荷不一致: got %s want %s", got, plain)
	}

	// Wrong passphrase
	if _, err := OpenPortable(sealed, "wrong-pass-123"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("错误口令应返回 ErrDecryptFailed，实际: %v", err)
	}

	// Tampered KDF parameter (AAD protection)
	var env PortableEnvelope
	if err := json.Unmarshal(sealed, &env); err != nil {
		t.Fatal(err)
	}
	env.KDF.Time = 2
	tamperedAAD, _ := json.Marshal(env)
	if _, err := OpenPortable(tamperedAAD, "strong-pass-123"); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("篡改 KDF 参数应触发 AAD 校验失败，实际: %v", err)
	}

	// Tampered ciphertext
	_ = json.Unmarshal(sealed, &env)
	ctBytes := []byte(env.Ciphertext)
	ctBytes[0] ^= 0x01
	env.Ciphertext = string(ctBytes)
	tamperedCT, _ := json.Marshal(env)
	if _, err := OpenPortable(tamperedCT, "strong-pass-123"); err == nil {
		t.Fatal("篡改密文应被拒绝")
	}

	// Weak passphrase
	if _, err := SealPortable(plain, "short"); !errors.Is(err, ErrWeakPassphrase) {
		t.Fatalf("短口令应返回 ErrWeakPassphrase，实际: %v", err)
	}

	// DPAPI header detection
	if DetectBackupFormat(append([]byte("FERRY-STATE\x01"), []byte("abc")...)) != "dpapi" {
		t.Fatal("未识别 DPAPI 格式")
	}
}
