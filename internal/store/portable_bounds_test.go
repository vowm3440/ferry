package store

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
)

func TestPortableFullPlaintextBoundary(t *testing.T) {
	plain := append([]byte{'"'}, bytes.Repeat([]byte{'x'}, (8<<20)-2)...)
	plain = append(plain, '"')
	sealed, err := SealPortable(plain, "boundary-pass")
	if err != nil {
		t.Fatal(err)
	}
	got, err := OpenPortable(sealed, "boundary-pass")
	if err != nil || !bytes.Equal(plain, got) {
		t.Fatalf("valid 8 MiB payload failed to round-trip: %v", err)
	}
	if _, err := SealPortable(append(plain, ' '), "boundary-pass"); err == nil {
		t.Fatal("accepted valid JSON one byte over 8 MiB")
	}
}

func TestPortableEnvelopeValidationBeforeDecryption(t *testing.T) {
	sealed, err := SealPortable([]byte(`{}`), "boundary-pass")
	if err != nil {
		t.Fatal(err)
	}
	change := func(from, to string) []byte {
		return bytes.Replace(sealed, []byte(from), []byte(to), 1)
	}
	for name, data := range map[string][]byte{
		"trailing":      append(bytes.Clone(sealed), []byte(`{}`)...),
		"case":          change(`"kdf"`, `"Kdf"`),
		"duplicate":     change(`"version":1`, `"version":1,"version":1`),
		"duplicate KDF": change(`"time":3`, `"time":3,"time":3`),
		"version":       change(`"version":1`, `"version":2`),
		"unknown":       change(`"version":1`, `"new":true,"version":1`),
		"KDF cap":       change(`"memory":65536`, `"memory":262145`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := OpenPortable(data, "boundary-pass"); !errors.Is(err, ErrInvalidBackupFormat) {
				t.Fatalf("invalid metadata accepted or passed to decryption: %v", err)
			}
		})
	}
	var env PortableEnvelope
	if err := json.Unmarshal(sealed, &env); err != nil {
		t.Fatal(err)
	}
	env.Ciphertext = base64.StdEncoding.EncodeToString(make([]byte, (8<<20)+16+1))
	data, _ := json.Marshal(env)
	if _, _, _, _, err := decodePortableEnvelope(data); !errors.Is(err, ErrInvalidBackupFormat) {
		t.Fatalf("oversized decoded ciphertext reached the KDF: %v", err)
	}
}
