//go:build !windows

package uwp

import "errors"

func ListApps() ([]App, error) {
	return []App{}, errors.New("UWP 回环豁免仅支持 Windows")
}

func SetLoopbackExemptions([]string) error {
	return errors.New("UWP 回环豁免仅支持 Windows")
}
