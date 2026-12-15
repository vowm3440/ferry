//go:build windows

package app

import "ferry/internal/ipc"

func (s *Session) omhyServiceDir() string {
	if _, ok := s.serviceCtrl.(*WindowsServiceController); !ok {
		return ""
	}
	info, err := ipc.QueryServiceStatus(ipc.ServiceName)
	if err != nil || !info.Installed {
		return ""
	}
	paths, err := ipc.ServicePaths()
	if err != nil {
		return ""
	}
	return paths.ServiceDir
}
