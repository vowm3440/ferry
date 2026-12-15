package userpaths

import (
	"errors"
	"os"
	"path/filepath"
)

func ResolveConfigDir(override, executable, localAppData, fallback string) (string, error) {
	if override != "" {
		return filepath.Abs(override)
	}
	exe, err := filepath.Abs(executable)
	if err != nil {
		return "", err
	}
	root := filepath.Dir(exe)
	portable := filepath.Join(root, "data")
	if info, err := os.Stat(portable); err == nil && info.IsDir() {
		return portable, nil
	}
	if _, err := os.Stat(filepath.Join(root, ".portable")); err == nil {
		return portable, nil
	}
	if localAppData == "" {
		localAppData = fallback
	}
	if localAppData == "" {
		return "", errors.New("cannot determine local application data directory")
	}
	return filepath.Abs(filepath.Join(localAppData, "Ferry"))
}

func SelectLocalAppData(environment, knownFolder, cacheDir, homeDir string) string {
	for _, candidate := range []string{environment, knownFolder, cacheDir} {
		if candidate != "" {
			return candidate
		}
	}
	if homeDir != "" {
		return filepath.Join(homeDir, "AppData", "Local")
	}
	return ""
}
