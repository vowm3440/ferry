package app

import (
	"context"
	"errors"
)

type ProxyController interface {
	Enable(int) error
	Disable() error
	Status() (bool, string, error)
}
type SysProxyStatus struct {
	Enabled bool     `json:"enabled"`
	Address string   `json:"address"`
	Bypass  []string `json:"bypass"`
}

func (s *Session) SetProxyController(proxy ProxyController) {
	s.mu.Lock()
	s.proxyMu.Lock()
	s.proxy = proxy
	s.proxyMu.Unlock()
	s.mu.Unlock()
}

func (s *System) SetSysProxy(ctx context.Context, on bool) error {
	s.session.mu.Lock()
	if s.session.proxy == nil {
		s.session.mu.Unlock()
		return errors.New("系统代理控制器未初始化")
	}
	if on && s.session.state(ctx).Status != "running" {
		s.session.mu.Unlock()
		return errors.New("请先启动内核，再启用系统代理")
	}
	var err error
	if on {
		err = s.session.proxy.Enable(int(s.session.config.Inbound.MixedPort))
	} else {
		err = s.session.proxy.Disable()
	}
	if err != nil {
		s.session.mu.Unlock()
		return err
	}
	s.session.recovery.proxyWanted = on
	sceneStatus, emitScene := s.session.markSceneManualOverrideLocked()
	s.session.mu.Unlock()
	s.session.emitSceneStatus(sceneStatus, emitScene)
	return nil
}
func (s *System) SysProxyStatus(context.Context) (SysProxyStatus, error) {
	s.session.mu.Lock()
	defer s.session.mu.Unlock()
	if s.session.proxy == nil {
		return SysProxyStatus{}, errors.New("系统代理控制器未初始化")
	}
	on, address, err := s.session.proxy.Status()
	return SysProxyStatus{Enabled: on, Address: address, Bypass: []string{"<local>", "localhost", "127.*", "[::1]"}}, err
}

// RestoreSystemProxy disables system proxy immediately without contending on Session.mu
// so WM_ENDSESSION shutdown hooks can finish well within Windows' 5-second timeout.
func (s *Session) RestoreSystemProxy() error {
	s.proxyMu.RLock()
	proxy := s.proxy
	s.proxyMu.RUnlock()
	if proxy != nil {
		return proxy.Disable()
	}
	return nil
}
