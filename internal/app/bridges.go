package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ferry/internal/routing"
	"ferry/internal/spec"
	"ferry/internal/spec/policy"
	"ferry/internal/xraypin"
)

var (
	omhySearchDirs        = defaultOMHYSearchDirs
	omhyBundledLookup     = xraypin.ResolveBundledOMHY
	omhyBundledFileLookup = xraypin.ResolveBundledOMHYFile
)

func defaultOMHYSearchDirs() []string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return nil
	}
	return []string{filepath.Dir(exe)}
}

func (s *Session) omhyBundledReady() bool {
	if _, ok := omhyBundledLookup(omhySearchDirs()...); ok {
		return true
	}
	if dir := s.omhyServiceDir(); dir != "" {
		_, ok := omhyBundledFileLookup(dir)
		return ok
	}
	return false
}

func (s *Session) omhyReadyFunc() func() bool {
	var done, ready bool
	return func() bool {
		if !done {
			ready = s.omhyBundledReady()
			done = true
		}
		return ready
	}
}

func bridgeEnabledWith(cfg spec.RunSpec, kind string, bundledOMHY func() bool) bool {
	switch kind {
	case "omhy":
		if cfg.OMHYBridge.Enabled {
			return true
		}
		if bundledOMHY == nil {
			return false
		}
		_, ok := spec.ResolveOMHYBridgeWith(cfg.OMHYBridge, func() (string, bool) {
			return "", bundledOMHY()
		})
		return ok
	case "xray":
		return cfg.XrayBridge.Enabled
	default:
		return kind == ""
	}
}

func bridgeName(kind string) string {
	if kind == "omhy" {
		return "oh-my-hysteria"
	}
	return "Xray"
}

func bridgeRequiredError(kind string) error {
	name := bridgeName(kind)
	return fmt.Errorf("该节点需要启用「%s 辅核桥接」：请先在「设置 → 代理与入站」配置并锁定本地 %s.exe", name, strings.ToLower(name))
}

// Group members can also refer to other groups and built-in targets. Only
// concrete nodes have a bridge requirement of their own.
func (s *Session) nodeBridgeStatus(cfg spec.RunSpec, id string) (spec.Node, string) {
	bundled := s.omhyReadyFunc()
	for _, node := range cfg.Nodes {
		if node.ID == id {
			kind := policy.NodeBridge(node.Outbound)
			if !bridgeEnabledWith(cfg, kind, bundled) {
				return node, kind
			}
			return node, ""
		}
	}
	return spec.Node{}, ""
}

func (s *Session) checkStartupBridge() error {
	if s.config.Mode == "direct" {
		return nil
	}
	group := routing.OutboundTag(s.config, "")
	target := desiredSelections(s.config, s.selected)[group]
	node, missing := s.nodeBridgeStatus(s.config, target)
	if missing == "" {
		return nil
	}
	name := bridgeName(missing)
	return fmt.Errorf("当前选中的节点「%s」需要启用 %s 辅核桥接；请先在「设置 → 代理与入站」配置并锁定本地 %s.exe，或在「节点」页切换为其他可用节点后再启动", node.DisplayName(), name, strings.ToLower(name))
}

// Keep settings-dependent warnings out of the immutable subscription snapshot.
func (v Subscription) withBridgeWarnings(cfg spec.RunSpec, nodes []spec.Node, bundledOMHY func() bool) Subscription {
	seen := make(map[string]bool)
	for _, node := range nodes {
		kind := policy.NodeBridge(node.Outbound)
		if bridgeEnabledWith(cfg, kind, bundledOMHY) || seen[kind] {
			continue
		}
		seen[kind] = true
		v.Warnings = append(v.Warnings, "使用导入的 "+bridgeName(kind)+" 节点前，请在「设置 → 代理与入站」配置并启用对应辅核桥接")
	}
	return v
}
