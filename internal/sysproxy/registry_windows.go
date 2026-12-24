//go:build windows

package sysproxy

import (
	"errors"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"time"
)

const settingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`
const notifyAttempts = 3

type windowsRegistry struct {
	root    registry.Key
	keyPath string
	notify  func() error
}

func NewWindows(journal Journal) *Manager {
	return New(windowsRegistry{root: registry.CURRENT_USER, keyPath: settingsKey, notify: notify}, journal)
}

func (r windowsRegistry) targetKey() string {
	if r.keyPath == "" {
		return settingsKey
	}
	return r.keyPath
}

func (r windowsRegistry) Read() (Config, error) {
	var result Config
	key, err := registry.OpenKey(r.root, r.targetKey(), registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("ProxyEnable")
	if err == nil {
		result.Enabled = uint32(value)
		result.Present |= 1
	} else if !errors.Is(err, registry.ErrNotExist) {
		return result, err
	}
	for _, field := range []struct {
		name  string
		value *string
		flag  uint8
	}{{"ProxyServer", &result.Server, 2}, {"ProxyOverride", &result.Bypass, 4}, {"AutoConfigURL", &result.PAC, 8}} {
		value, _, err := key.GetStringValue(field.name)
		if err == nil {
			*field.value = value
			result.Present |= field.flag
		} else if !errors.Is(err, registry.ErrNotExist) {
			return result, err
		}
	}
	return result, nil
}

func (r windowsRegistry) Write(value Config) error {
	key, _, err := registry.CreateKey(r.root, r.targetKey(), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if value.Present&1 != 0 {
		err = key.SetDWordValue("ProxyEnable", value.Enabled)
	} else {
		err = deleteValue(key, "ProxyEnable")
	}
	if err != nil {
		return err
	}
	for _, field := range []struct {
		name, value string
		flag        uint8
	}{{"ProxyServer", value.Server, 2}, {"ProxyOverride", value.Bypass, 4}, {"AutoConfigURL", value.PAC, 8}} {
		if value.Present&field.flag != 0 {
			err = key.SetStringValue(field.name, field.value)
		} else {
			err = deleteValue(key, field.name)
		}
		if err != nil {
			return err
		}
	}
	if r.notify != nil {
		return notifyWithRetry(r.notify)
	}
	return nil
}

func notifyWithRetry(notify func() error) error {
	var err error
	for attempt := range notifyAttempts {
		if err = notify(); err == nil {
			return nil
		}
		if attempt+1 < notifyAttempts {
			time.Sleep(25 * time.Millisecond)
		}
	}
	return err
}

func deleteValue(key registry.Key, name string) error {
	err := key.DeleteValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}
func notify() error {
	setOption := windows.NewLazySystemDLL("wininet.dll").NewProc("InternetSetOptionW")
	for _, option := range []uintptr{39, 37} {
		result, _, err := setOption.Call(0, option, 0, 0)
		if result == 0 {
			return err
		}
	}
	return nil
}
