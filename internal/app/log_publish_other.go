//go:build !windows

package app

import "os"

func publishLogFile(staging, target string) error {
	return os.Link(staging, target)
}
