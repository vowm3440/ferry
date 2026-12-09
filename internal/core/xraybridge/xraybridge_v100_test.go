//go:build windows

package xraybridge

import (
	"os/exec"
	"strings"
	"testing"
)

func TestV100SandboxSetsGoMemoryEnvAndRestrictedTokenBuilder(t *testing.T) {
	cmd := exec.Command(`C:\Tools\xray.exe`, "run", "-c", "stdin:")
	if err := configureSandboxCmd(cmd, `C:\Tools\xray.exe`, []byte(`{}`), false); err != nil {
		t.Fatal(err)
	}
	defer closeSandboxCmdToken(cmd)

	var hasMemLimit, hasGC bool
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "GOMEMLIMIT=") {
			hasMemLimit = true
		}
		if strings.HasPrefix(kv, "GOGC=") {
			hasGC = true
		}
	}
	if !hasMemLimit || !hasGC {
		t.Fatalf("expected GOMEMLIMIT and GOGC in sandboxed xray env, got %v", cmd.Env)
	}

	tok, err := createLowIntegrityRestrictedToken()
	if err != nil {
		t.Fatalf("createLowIntegrityRestrictedToken failed: %v", err)
	}
	_ = tok.Close()
}
