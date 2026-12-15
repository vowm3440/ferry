//go:build windows

package winsvc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The production installer is elevated. Inspect its executable flow here so
// package tests never send a quit, open the SCM or operate on ProgramData.
func TestInstallerLeavesServiceAndCredentialsToCheckedHelper(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "build", "installer.nsi"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(strings.ToLower(string(data)), "\n") {
		line = strings.TrimSpace(strings.SplitN(line, ";", 2)[0])
		if line != "" {
			lines = append(lines, line)
		}
	}
	script := strings.Join(lines, "\n")
	if !strings.Contains(script, "maintain-service uninstall-service --package") {
		t.Error("legacy helpers could accept the package removal verb and ignore its transaction arguments")
	}
	for _, command := range []string{"sc.exe ", "taskkill.exe", `$appdata\ferry`} {
		if strings.Contains(script, command) {
			t.Errorf("installer bypasses transaction with %q", command)
		}
	}
	for _, action := range []string{"refresh-installed-service", "uninstall-service"} {
		i := strings.Index(script, action)
		if i < 0 {
			t.Fatalf("missing installer helper action %s", action)
		}
		end := strings.Index(script[i:], "sectionend")
		if end < 0 {
			t.Fatal("missing end of installer section")
		}
		section := script[i : i+end]
		firstChange := -1
		for _, change := range []string{"\nwritereg", "\ndeletereg", "\ndelete ", "\ncreateshortcut"} {
			if pos := strings.Index(section, change); pos >= 0 && (firstChange < 0 || pos < firstChange) {
				firstChange = pos
			}
		}
		for _, gate := range []string{"pop ", "strcmp ", "seterrorlevel ", "abort"} {
			if firstChange < 0 || !strings.Contains(section[:firstChange], gate) {
				t.Errorf("%s can publish package changes without checking helper success (%s)", action, gate)
			}
		}
	}
}

func TestInstallerIncludesAndRemovesBundledRuleSets(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "build", "installer.nsi"))
	if err != nil {
		t.Fatal(err)
	}
	script := strings.ToLower(string(data))
	for _, fragment := range []string{
		`setoutpath "$instdir\rulesets"`, `file "${bindir}\rulesets\*.srs"`,
		`delete "$instdir\rulesets\*.srs"`, `rmdir "$instdir\rulesets"`,
		`file /nonfatal "${bindir}\oh-my-hysteria.exe"`, `delete "$instdir\oh-my-hysteria.exe"`,
	} {
		if !strings.Contains(script, fragment) {
			t.Errorf("installer misses bundled asset operation %q", fragment)
		}
	}
}
