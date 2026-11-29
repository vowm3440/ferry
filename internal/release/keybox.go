package release

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	keyEnvelopeFormat = "ferry-release-key-v1"
	keyArgonTime      = 3
	keyArgonMemoryKB  = 64 * 1024
	keyArgonThreads   = 4
	minKeyPassLen     = 12
)

type encryptedKeyEnvelope struct {
	Format     string `json:"format"`
	KDF        string `json:"kdf"`
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// EncryptSigningKey seals an ed25519 private key with Argon2id + AES-256-GCM.
func EncryptSigningKey(priv ed25519.PrivateKey, passphrase string) ([]byte, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid ed25519 private key length")
	}
	if len(passphrase) < minKeyPassLen {
		return nil, errors.New("passphrase must be at least 12 characters")
	}
	var salt [16]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, err
	}
	key := argon2.IDKey([]byte(passphrase), salt[:], keyArgonTime, keyArgonMemoryKB, keyArgonThreads, 32)
	defer clear(key)
	aead, err := newKeyAEAD(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	sealed := aead.Seal(nil, nonce, priv, []byte(keyEnvelopeFormat))
	env := encryptedKeyEnvelope{
		Format:     keyEnvelopeFormat,
		KDF:        "argon2id",
		Salt:       base64.StdEncoding.EncodeToString(salt[:]),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	}
	out, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// DecryptSigningKey unlocks a ferry-release-key-v1 encrypted key envelope.
func DecryptSigningKey(data []byte, passphrase string) (ed25519.PrivateKey, error) {
	if passphrase == "" {
		return nil, errors.New("passphrase required to decrypt signing key")
	}
	var env encryptedKeyEnvelope
	if err := json.Unmarshal(data, &env); err != nil || env.Format != keyEnvelopeFormat || env.KDF != "argon2id" {
		return nil, errors.New("invalid encrypted signing key envelope")
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil || len(salt) != 16 {
		return nil, errors.New("invalid signing key salt")
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil {
		return nil, errors.New("invalid signing key nonce")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil {
		return nil, errors.New("invalid signing key ciphertext")
	}
	key := argon2.IDKey([]byte(passphrase), salt, keyArgonTime, keyArgonMemoryKB, keyArgonThreads, 32)
	defer clear(key)
	aead, err := newKeyAEAD(key)
	if err != nil || len(nonce) != aead.NonceSize() {
		return nil, errors.New("invalid signing key cipher parameters")
	}
	plain, err := aead.Open(nil, nonce, ciphertext, []byte(keyEnvelopeFormat))
	if err != nil || len(plain) != ed25519.PrivateKeySize {
		return nil, errors.New("failed to decrypt signing key (wrong passphrase or corrupted file)")
	}
	return ed25519.PrivateKey(plain), nil
}

// ParseSigningKey loads either an encrypted ferry-release-key-v1 JSON envelope
// or a legacy base64 plaintext ed25519 private key.
func ParseSigningKey(data []byte, passphrase string) (ed25519.PrivateKey, bool, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		priv, err := DecryptSigningKey(trimmed, passphrase)
		return priv, true, err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(trimmed)))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return nil, false, errors.New("invalid ed25519 private key")
	}
	return ed25519.PrivateKey(raw), false, nil
}

func newKeyAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
