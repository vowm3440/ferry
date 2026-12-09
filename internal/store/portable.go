package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	PortableFormat     = "ferry-portable-v1"
	MinPassphraseRunes = 8
	MaxPassphraseRunes = 256

	portableArgonTime    uint32 = 3
	portableArgonMemory  uint32 = 64 * 1024
	portableArgonThreads uint8  = 4
	portableArgonKeyLen  uint32 = 32
	portableSaltLen             = 16
	portableNonceLen            = 12
	portableTagLen              = 16
	MaxPortableBytes            = 4*((MaxBytes+portableTagLen+2)/3) + (64 << 10)
)

var (
	ErrInvalidBackupFormat = errors.New("备份文件格式无效或已损坏")
	ErrDecryptFailed       = errors.New("口令错误或备份文件已被篡改")
	ErrWeakPassphrase      = errors.New("备份口令长度须在 8 到 256 个字符之间")
)

type PortableKDF struct {
	Name    string `json:"name"`
	Salt    string `json:"salt"`
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory"`
	Threads uint8  `json:"threads"`
	KeyLen  uint32 `json:"keyLen"`
}

type PortableEnvelope struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	KDF        PortableKDF `json:"kdf"`
	Cipher     string      `json:"cipher"`
	Nonce      string      `json:"nonce"`
	Ciphertext string      `json:"ciphertext"`
}

// DetectBackupFormat classifies raw backup bytes as "dpapi", "portable", or "".
func DetectBackupFormat(data []byte) string {
	if bytes.HasPrefix(data, []byte(DPAPIHeader)) && len(data) > len(DPAPIHeader) && len(data) <= MaxDPAPIBytes {
		return "dpapi"
	}
	if _, _, _, _, err := decodePortableEnvelope(data); err == nil {
		return "portable"
	}
	return ""
}

// SealPortable encrypts JSON payload using Argon2id + AES-256-GCM with AAD.
func SealPortable(plain []byte, passphrase string) ([]byte, error) {
	if len(plain) == 0 || len(plain) > MaxBytes || !json.Valid(plain) {
		return nil, errors.New("备份内容无效或超过大小限制")
	}
	if n := utf8.RuneCountInString(passphrase); n < MinPassphraseRunes || n > MaxPassphraseRunes {
		return nil, ErrWeakPassphrase
	}
	salt := make([]byte, portableSaltLen)
	nonce := make([]byte, portableNonceLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, errors.New("无法生成加密随机盐")
	}
	if _, err := rand.Read(nonce); err != nil {
		return nil, errors.New("无法生成加密随机向量")
	}
	env := PortableEnvelope{
		Format:  PortableFormat,
		Version: 1,
		KDF: PortableKDF{
			Name:    "argon2id",
			Salt:    base64.StdEncoding.EncodeToString(salt),
			Time:    portableArgonTime,
			Memory:  portableArgonMemory,
			Threads: portableArgonThreads,
			KeyLen:  portableArgonKeyLen,
		},
		Cipher: "aes-256-gcm",
		Nonce:  base64.StdEncoding.EncodeToString(nonce),
	}
	ciphertext, err := sealWithArgon(plain, passphrase, salt, nonce, env)
	if err != nil {
		return nil, err
	}
	env.Ciphertext = base64.StdEncoding.EncodeToString(ciphertext)
	return json.Marshal(env)
}

func sealWithArgon(plain []byte, passphrase string, salt, nonce []byte, env PortableEnvelope) ([]byte, error) {
	passBytes := []byte(passphrase)
	defer clear(passBytes)
	key := argon2.IDKey(passBytes, salt, env.KDF.Time, env.KDF.Memory, env.KDF.Threads, env.KDF.KeyLen)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errors.New("无法初始化加密算法")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errors.New("无法初始化认证加密")
	}
	return gcm.Seal(nil, nonce, plain, portableAAD(env)), nil
}

// OpenPortable verifies KDF metadata (via AAD) and decrypts a portable backup.
func OpenPortable(data []byte, passphrase string) ([]byte, error) {
	if len(data) == 0 || len(data) > MaxPortableBytes {
		return nil, ErrInvalidBackupFormat
	}
	if passphrase == "" || utf8.RuneCountInString(passphrase) > MaxPassphraseRunes {
		return nil, ErrDecryptFailed
	}
	env, salt, nonce, ciphertext, err := decodePortableEnvelope(data)
	if err != nil {
		return nil, err
	}
	passBytes := []byte(passphrase)
	defer clear(passBytes)
	key := argon2.IDKey(passBytes, salt, env.KDF.Time, env.KDF.Memory, env.KDF.Threads, env.KDF.KeyLen)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrDecryptFailed
	}
	plain, err := gcm.Open(nil, nonce, ciphertext, portableAAD(env))
	if err != nil {
		return nil, ErrDecryptFailed
	}
	if len(plain) == 0 || len(plain) > MaxBytes || !json.Valid(plain) {
		return nil, ErrInvalidBackupFormat
	}
	return plain, nil
}

func decodePortableEnvelope(data []byte) (PortableEnvelope, []byte, []byte, []byte, error) {
	var env PortableEnvelope
	if len(data) == 0 || len(data) > MaxPortableBytes || !decodePortableFields(data, &env) {
		return env, nil, nil, nil, ErrInvalidBackupFormat
	}
	if env.Format != PortableFormat || env.Version != 1 || env.Cipher != "aes-256-gcm" {
		return env, nil, nil, nil, ErrInvalidBackupFormat
	}
	if env.KDF.Name != "argon2id" || env.KDF.Time < 1 || env.KDF.Time > 10 || env.KDF.Memory < 8*1024 || env.KDF.Memory > 256*1024 || env.KDF.Threads < 1 || env.KDF.Threads > 16 || env.KDF.KeyLen != 32 {
		return env, nil, nil, nil, ErrInvalidBackupFormat
	}
	salt := decodeBase64Field(env.KDF.Salt, portableSaltLen, portableSaltLen)
	nonce := decodeBase64Field(env.Nonce, portableNonceLen, portableNonceLen)
	ciphertext := decodeBase64Field(env.Ciphertext, portableTagLen+1, MaxBytes+portableTagLen)
	if salt == nil || nonce == nil || ciphertext == nil {
		return env, nil, nil, nil, ErrInvalidBackupFormat
	}
	return env, salt, nonce, ciphertext, nil
}

func decodeBase64Field(field string, minBytes, maxBytes int) []byte {
	encoding := base64.StdEncoding.Strict()
	if len(field) < encoding.EncodedLen(minBytes) || len(field) > encoding.EncodedLen(maxBytes) {
		return nil
	}
	decoded, err := encoding.DecodeString(field)
	if err != nil || len(decoded) < minBytes || len(decoded) > maxBytes || encoding.EncodedLen(len(decoded)) != len(field) {
		return nil
	}
	return decoded
}

func portableAAD(env PortableEnvelope) []byte {
	return []byte(fmt.Sprintf(
		"%s|v=%d|cipher=%s|kdf=%s|t=%d|m=%d|p=%d|k=%d|salt=%s",
		env.Format, env.Version, env.Cipher, env.KDF.Name,
		env.KDF.Time, env.KDF.Memory, env.KDF.Threads, env.KDF.KeyLen, env.KDF.Salt,
	))
}
