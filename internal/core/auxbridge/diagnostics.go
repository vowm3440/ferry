package auxbridge

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"time"
)

// NetworkDiagnostic classifies untrusted child output and dial errors. Never
// include the input in the result, even when there is no recognizable cause.
func NetworkDiagnostic(raw string) string {
	return networkDiagnostic(strings.ToLower(raw))
}

func networkDiagnostic(s string) string {
	switch {
	case strings.Contains(s, "wsaemsgsize"), strings.Contains(s, "message too long"), strings.Contains(s, "message sent on a datagram socket was larger"):
		return "UDP 数据包过大，请检查路径 MTU"
	case strings.Contains(s, "x509"), strings.Contains(s, "certificate"):
		return "TLS 证书校验失败"
	case strings.Contains(s, "authentication"), strings.Contains(s, "auth failed"), strings.Contains(s, "unauthorized"):
		return "鉴权失败"
	case strings.Contains(s, "no such host"), strings.Contains(s, "lookup "), strings.Contains(s, "dns"):
		return "DNS 解析失败"
	case strings.Contains(s, "timeout"), strings.Contains(s, "timed out"), strings.Contains(s, "deadline exceeded"):
		return "握手或连接超时"
	case strings.Contains(s, "connection refused"), strings.Contains(s, "actively refused"):
		return "连接被拒绝"
	case strings.Contains(s, "tls"), strings.Contains(s, "handshake"):
		return "TLS 握手失败"
	}
	return ""
}

func diagnostic(line []byte) string {
	s := strings.ToLower(string(line))
	if reason := networkDiagnostic(s); reason != "" {
		return reason
	}
	switch {
	case strings.Contains(s, "address already in use"), strings.Contains(s, "only one usage"):
		return "本地端口已被占用"
	case strings.Contains(s, "out of memory"):
		return "辅核内存不足"
	case strings.Contains(s, "config"), strings.Contains(s, "yaml"):
		return "请检查辅核配置"
	case strings.Contains(s, "presto"):
		return "Presto 混淆异常"
	case strings.Contains(s, "quic"):
		return "QUIC 连接异常"
	default:
		return "辅核输出了诊断信息，原文已隐藏"
	}
}

// Always drain the pipe and maintain the exit tail, even after exhausting
// the child's lifetime budget of 256 diagnostics. Only inspect the first
// 2 KiB of each line and forward at most four messages per ten seconds.
func (p *Process) drain(r io.Reader) {
	reader := bufio.NewReaderSize(r, 2048)
	var reset time.Time
	var sent, total int
	for {
		line, more, err := reader.ReadLine()
		if err != nil {
			return
		}
		if len(bytes.TrimSpace(line)) > 0 {
			msg := diagnostic(line)
			if len(p.tail) == 3 {
				copy(p.tail, p.tail[1:])
				p.tail = p.tail[:2]
			}
			p.tail = append(p.tail, msg)
			if now := time.Now(); !now.Before(reset) {
				reset, sent = now.Add(10*time.Second), 0
			}
			if total < 256 && sent < cap(p.diagnostics) {
				select {
				case p.diagnostics <- msg:
					sent++
					total++
				default:
				}
			}
		}
		for more {
			_, more, err = reader.ReadLine()
			if err != nil {
				return
			}
		}
	}
}

func (p *Process) startupExit() error {
	msg := "辅核启动后意外退出，请检查版本和配置"
	if len(p.tail) > 0 {
		msg += "（" + strings.Join(p.tail, "；") + "）"
	}
	return errors.New(msg)
}

// Watch delivers bounded diagnostics to one consumer until cancellation or
// exit. The channel closes after Wait, so the last report includes final output.
func (p *Process) Watch(ctx context.Context, report func(detail string, exited bool)) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-p.diagnostics:
			if ctx.Err() != nil {
				return
			}
			if !ok {
				report(strings.Join(p.tail, "；"), true)
				return
			}
			report(msg, false)
		}
	}
}
