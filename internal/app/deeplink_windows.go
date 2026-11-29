//go:build windows

package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const defaultDeepLinkKeyPath = `Software\Classes\ferry`

type DeepLinkRegistrar interface {
	Registered() (bool, error)
	SetRegistered(enabled bool) error
}

type RegistryDeepLink struct {
	KeyPath        string
	MachineKeyPath string
	machineRoot    registry.Key
	Executable     string
}

func NewWindowsDeepLinkRegistrar(executable string) *RegistryDeepLink {
	return &RegistryDeepLink{
		KeyPath:        defaultDeepLinkKeyPath,
		MachineKeyPath: defaultDeepLinkKeyPath,
		machineRoot:    registry.LOCAL_MACHINE,
		Executable:     filepath.Clean(executable),
	}
}

func (r *RegistryDeepLink) effectiveMachineRoot() registry.Key {
	if r.machineRoot != 0 {
		return r.machineRoot
	}
	return registry.LOCAL_MACHINE
}

func (r *RegistryDeepLink) Registered() (bool, error) {
	want := `"` + filepath.Clean(r.Executable) + `" "%1"`
	found, matched, err := readDeepLinkMatch(registry.CURRENT_USER, r.KeyPath, want)
	if err != nil {
		return false, err
	}
	if found {
		return matched, nil
	}
	if r.MachineKeyPath == "" {
		return false, nil
	}
	_, matched, err = readDeepLinkMatch(r.effectiveMachineRoot(), r.MachineKeyPath, want)
	if err != nil {
		return false, err
	}
	return matched, nil
}

func readDeepLinkMatch(hive registry.Key, root, want string) (found bool, matched bool, err error) {
	key, err := registry.OpenKey(hive, root+`\shell\open\command`, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, errors.New("无法读取深链协议注册状态")
	}
	defer key.Close()
	val, _, err := key.GetStringValue("")
	if errors.Is(err, registry.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, errors.New("无法读取深链协议命令")
	}
	return true, strings.EqualFold(strings.TrimSpace(val), want), nil
}

func (r *RegistryDeepLink) SetRegistered(enabled bool) error {
	if !filepath.IsAbs(r.Executable) {
		return errors.New("应用路径无效，无法配置系统深链协议")
	}
	if enabled {
		return writeDeepLinkTreeAt(registry.CURRENT_USER, r.KeyPath, filepath.Clean(r.Executable))
	}
	if err := deleteDeepLinkTreeAt(registry.CURRENT_USER, r.KeyPath); err != nil {
		return err
	}
	if r.MachineKeyPath == "" {
		return nil
	}
	want := `"` + filepath.Clean(r.Executable) + `" "%1"`
	_, matched, err := readDeepLinkMatch(r.effectiveMachineRoot(), r.MachineKeyPath, want)
	if err != nil || !matched {
		return nil
	}
	if err := deleteDeepLinkTreeAt(r.effectiveMachineRoot(), r.MachineKeyPath); err != nil {
		return errors.New("系统级深链协议由安装程序注册，需要管理员权限或卸载程序才能注销")
	}
	return nil
}

func writeDeepLinkTreeAt(hive registry.Key, root, exe string) error {
	base, _, err := registry.CreateKey(hive, root, registry.SET_VALUE)
	if err != nil {
		return errors.New("无法创建深链协议注册表项")
	}
	defer base.Close()
	if base.SetStringValue("", "URL:Ferry Protocol") != nil || base.SetStringValue("URL Protocol", "") != nil {
		return errors.New("无法写入深链协议属性")
	}
	icon, _, err := registry.CreateKey(hive, root+`\DefaultIcon`, registry.SET_VALUE)
	if err != nil {
		return errors.New("无法写入深链协议图标")
	}
	_ = icon.SetStringValue("", `"`+exe+`",0`)
	icon.Close()
	cmd, _, err := registry.CreateKey(hive, root+`\shell\open\command`, registry.SET_VALUE)
	if err != nil {
		return errors.New("无法创建深链协议启动命令")
	}
	defer cmd.Close()
	if err := cmd.SetStringValue("", `"`+exe+`" "%1"`); err != nil {
		return errors.New("无法写入深链协议启动命令")
	}
	return nil
}

func deleteDeepLinkTreeAt(hive registry.Key, root string) error {
	subkeys := []string{
		root + `\shell\open\command`,
		root + `\shell\open`,
		root + `\shell`,
		root + `\DefaultIcon`,
		root,
	}
	for _, k := range subkeys {
		if err := registry.DeleteKey(hive, k); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return errors.New("无法注销系统深链协议")
		}
	}
	return nil
}

func (s *Session) SetDeepLinkRegistrar(registrar DeepLinkRegistrar) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deepLinkReg = registrar
}

func (s *System) DeepLinkStatus(context.Context) (bool, error) {
	s.session.mu.Lock()
	reg := s.session.deepLinkReg
	s.session.mu.Unlock()
	if reg == nil {
		return false, nil
	}
	return reg.Registered()
}

func (s *System) SetDeepLinkRegistered(_ context.Context, on bool) error {
	s.session.mu.Lock()
	reg := s.session.deepLinkReg
	s.session.mu.Unlock()
	if reg == nil {
		return errors.New("当前运行环境不支持深链协议注册")
	}
	return reg.SetRegistered(on)
}
