//go:build windows

package xraybridge

import (
	"os/exec"
	"strings"
	"testing"
)

func TestV100SandboxSetsGoMemoryEnvAndRestrictedTokenBuilder(t *testing.T) {
	cmd := exec.Command(`C:\Tools\xray.exe`, "run", "-c", "stdin:")
	configureSandboxCmd(cmd, `C:\Tools\xray.exe`, []byte(`{}`))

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
