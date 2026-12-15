package spec

import "ferry/internal/xraypin"

// ResolveOMHYBridge resolves cfg into an effective OMHY bridge configuration.
// In default/auto state (!Enabled && !Disabled && BinaryPath == "" && SHA256 == ""),
// it checks searchDirs (or the running executable's directory if omitted) for a
// bundled oh-my-hysteria.exe matching xraypin.BundledOMHYSHA256.
func ResolveOMHYBridge(cfg XrayBridgeConfig, searchDirs ...string) (XrayBridgeConfig, bool) {
	return ResolveOMHYBridgeWith(cfg, func() (string, bool) {
		return xraypin.ResolveBundledOMHY(searchDirs...)
	})
}

// ResolveOMHYBridgeWith resolves cfg using a caller-supplied bundled binary lookup.
func ResolveOMHYBridgeWith(cfg XrayBridgeConfig, lookup func() (string, bool)) (XrayBridgeConfig, bool) {
	if cfg.Disabled || cfg.Enabled || cfg.BinaryPath != "" || cfg.SHA256 != "" {
		return cfg, false
	}
	if lookup == nil {
		return cfg, false
	}
	path, ok := lookup()
	if !ok {
		return cfg, false
	}
	return XrayBridgeConfig{
		Enabled:    true,
		BinaryPath: path,
		SHA256:     xraypin.BundledOMHYSHA256,
	}, true
}
