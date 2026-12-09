package app

import (
	"context"
	"errors"
	"strconv"

	"ferry/internal/ipc"
)

// The current GUI keeps ownership of the exact running core and proxy while
// the prospective GUI opens its session and confirms both without mutations.
type ServiceHandoff struct {
	Running    bool   `json:"running"`
	InstanceID string `json:"instanceId"`
	Port       uint16 `json:"port"`
	Proxy      bool   `json:"proxy"`
}

type ServiceRelauncher func(context.Context, ServiceHandoff) (func(bool) error, error)

func (s *Session) ConfirmServiceHandoff(ctx context.Context, offer ServiceHandoff) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.remote.Status
	if reader, ok := s.remote.(interface {
		HandoffStatus(context.Context) (ipc.State, error)
	}); ok {
		status = reader.HandoffStatus
	}
	st, err := status(ctx)
	if err != nil {
		return err
	}
	if !st.ServiceMode || (!offer.Running && (st.Status != "stopped" || offer.Proxy)) {
		return errors.New("无法接管预期的系统服务")
	}
	if offer.Running && (st.Status != "running" || offer.InstanceID == "" || offer.InstanceID != st.CoreInstanceID || offer.Port == 0 || offer.Port != st.MixedPort) {
		return errors.New("原服务内核实例或代理端口已改变")
	}
	if offer.Proxy {
		if s.proxy == nil {
			return errors.New("系统代理恢复记录不可用")
		}
		on, address, err := s.proxy.Status()
		if err != nil || !on || address != "127.0.0.1:"+strconv.Itoa(int(offer.Port)) {
			return errors.New("无法确认交接的系统代理")
		}
	}
	s.recovery = recoveryState{desired: offer.Running, proxyWanted: offer.Proxy}
	return ctx.Err()
}
