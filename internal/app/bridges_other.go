//go:build !windows

package app

func (s *Session) omhyServiceDir() string { return "" }
