//go:build ignore

// Command sign-release generates a signed update manifest and .sig file for GitHub Releases,
// and optionally wraps a plaintext ed25519 private key in an Argon2id+AES-256-GCM envelope.
//
// Usage (sign with encrypted key or env var):
//   $env:FERRY_RELEASE_KEY_PASSPHRASE = "..."
//   go run ./scripts/sign-release.go -key C:\offline\release-ed25519.enc.json -version 0.4.0 -channel stable -file dist/Ferry-0.4.0-windows-amd64-setup.exe -url https://github.com/vowm3440/ferry/releases/download/v0.4.0/Ferry-0.4.0-windows-amd64-setup.exe
//
// Usage (encrypt an existing plaintext key):
//   $env:FERRY_RELEASE_KEY_PASSPHRASE = "..."
//   go run ./scripts/sign-release.go -key .keys/release-ed25519.key -encrypt-out C:\offline\release-ed25519.enc.json
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"ferry/internal/release"
)

type manifestDoc struct {
	Version string `json:"version"`
	Channel string `json:"channel"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

func main() {
	keyPath := flag.String("key", ".keys/release-ed25519.key", "path to ed25519 private key (encrypted JSON or base64)")
	keyEnv := flag.String("key-env", "", "environment variable containing the private key (avoids writing plaintext key to disk)")
	passEnv := flag.String("passphrase-env", "FERRY_RELEASE_KEY_PASSPHRASE", "environment variable holding passphrase for encrypted key")
	encryptOut := flag.String("encrypt-out", "", "encrypt loaded private key to this path and exit")
	version := flag.String("version", "", "SemVer version without 'v' prefix (e.g. 0.4.0)")
	channel := flag.String("channel", "stable", "update channel (stable, beta, or alpha)")
	artifact := flag.String("file", "", "path to release installer or zip file")
	downloadURL := flag.String("url", "", "HTTPS download URL of the artifact")
	outDir := flag.String("out", "dist", "directory to write manifest-<channel>.json and .sig")
	flag.Parse()

	passphrase := os.Getenv(*passEnv)
	priv, encrypted, err := loadPrivateKey(*keyPath, *keyEnv, passphrase)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer clear(priv)

	if *encryptOut != "" {
		if err := encryptKeyFile(priv, passphrase, *encryptOut); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("Encrypted signing key written to %s\n", *encryptOut)
		return
	}
	if !encrypted && *keyEnv == "" && strings.Contains(filepath.ToSlash(*keyPath), ".keys/") {
		fmt.Fprintln(os.Stderr, "WARNING: using plaintext key inside workspace .keys/; move it offline or encrypt with -encrypt-out.")
	}
	if *version == "" || *artifact == "" || *downloadURL == "" {
		fmt.Fprintln(os.Stderr, "missing required flags: -version, -file, -url")
		os.Exit(2)
	}
	if *channel != "stable" && *channel != "beta" && *channel != "alpha" {
		fmt.Fprintf(os.Stderr, "invalid update channel %q (expected stable, beta, or alpha)\n", *channel)
		os.Exit(2)
	}
	digest, size, err := hashArtifact(*artifact)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := writeSignedManifest(*outDir, *channel, manifestDoc{
		Version: *version, Channel: *channel, URL: *downloadURL, SHA256: digest, Size: size,
	}, priv); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func loadPrivateKey(path, envName, passphrase string) (ed25519.PrivateKey, bool, error) {
	var raw []byte
	if envName != "" {
		val := strings.TrimSpace(os.Getenv(envName))
		if val == "" {
			return nil, false, fmt.Errorf("environment variable %s is empty", envName)
		}
		raw = []byte(val)
	} else {
		var err error
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, false, fmt.Errorf("read private key: %w", err)
		}
	}
	return release.ParseSigningKey(raw, passphrase)
}

func encryptKeyFile(priv ed25519.PrivateKey, passphrase, outPath string) error {
	sealed, err := release.EncryptSigningKey(priv, passphrase)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return err
	}
	return os.WriteFile(outPath, sealed, 0o600)
}

func hashArtifact(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), size, nil
}

func writeSignedManifest(outDir, channel string, doc manifestDoc, priv ed25519.PrivateKey) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, raw)) + "\n"
	manifestPath := filepath.Join(outDir, "manifest-"+channel+".json")
	sigPath := manifestPath + ".sig"
	if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(sigPath, []byte(sig), 0o644); err != nil {
		return err
	}
	fmt.Printf("Signed %s and %s\n", manifestPath, sigPath)
	return nil
}
