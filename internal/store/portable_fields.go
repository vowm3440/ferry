package store

import (
	"bytes"
	"encoding/json"
	"io"
)

func decodePortableFields(data []byte, env *PortableEnvelope) bool {
	var kdf json.RawMessage
	if !decodeBackupObject(data, map[string]any{
		"format": &env.Format, "version": &env.Version, "cipher": &env.Cipher,
		"nonce": &env.Nonce, "ciphertext": &env.Ciphertext, "kdf": &kdf,
	}) {
		return false
	}
	return decodeBackupObject(kdf, map[string]any{
		"name": &env.KDF.Name, "salt": &env.KDF.Salt, "time": &env.KDF.Time,
		"memory": &env.KDF.Memory, "threads": &env.KDF.Threads, "keyLen": &env.KDF.KeyLen,
	})
}

// Each field must occur exactly once with its canonical v1 spelling.
func decodeBackupObject(data []byte, required map[string]any) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		target := required[key]
		if err != nil || !ok || target == nil || dec.Decode(target) != nil {
			return false
		}
		delete(required, key)
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') || len(required) != 0 {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}
