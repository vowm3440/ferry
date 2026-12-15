package auxbridge

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"time"

	"ferry/internal/spec"
)

// Endpoint describes one authenticated loopback SOCKS5 bridge target.
type Endpoint struct {
	NodeID   string
	Port     uint16
	Username string
	Password string
}

// AllocateEndpoints preserves node order and reserves all listeners together
// so the kernel can't issue the same port twice within this batch.
func AllocateEndpoints(nodes []spec.ParsedNode) ([]Endpoint, map[string]Endpoint, error) {
	list := make([]Endpoint, 0, len(nodes))
	byID := make(map[string]Endpoint, len(nodes))
	for _, n := range nodes {
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, nil, errors.New("无法为辅核分配本机回环端口")
		}
		defer ln.Close()
		var buf [36]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return nil, nil, errors.New("无法生成桥接随机凭据")
		}
		ep := Endpoint{
			NodeID:   n.ID,
			Port:     uint16(ln.Addr().(*net.TCPAddr).Port),
			Username: base64.RawURLEncoding.EncodeToString(buf[:18]),
			Password: base64.RawURLEncoding.EncodeToString(buf[18:]),
		}
		list = append(list, ep)
		byID[n.ID] = ep
	}
	return list, byID, nil
}

// WaitReady gives all listeners one startup deadline. A child exit interrupts
// outstanding TCP dials even if another listener has already become reachable.
func (p *Process) WaitReady(ctx context.Context, endpoints []Endpoint) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ready := make(chan struct{}, len(endpoints))
	for _, ep := range endpoints {
		go probePort(probe, ep.Port, ready)
	}
	for range endpoints {
		select {
		case <-p.done:
			return p.startupExit()
		case <-probe.Done():
			if err := ctx.Err(); err != nil {
				return err
			}
			return errors.New("等待辅核本地端口就绪超时")
		case <-ready:
		}
	}
	if err := p.CheckRunning(); err != nil {
		return err
	}
	return ctx.Err()
}

func probePort(ctx context.Context, port uint16, ready chan<- struct{}) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	dialer := net.Dialer{Timeout: 150 * time.Millisecond}
	for ctx.Err() == nil {
		conn, err := dialer.DialContext(ctx, "tcp4", addr)
		if err == nil {
			_ = conn.Close()
			ready <- struct{}{}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(60 * time.Millisecond):
		}
	}
}
