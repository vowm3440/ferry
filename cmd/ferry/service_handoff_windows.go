//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"ferry/internal/app"
	"ferry/internal/instance"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"golang.org/x/sys/windows"
)

const handoffReady = "ferry-service-adopted-v2\n"
const handoffContinue = "ferry-service-commit-v2\n"
const handoffWaiting = "ferry-service-accepted-v2\n"

type serviceOffer struct {
	Lease  windows.Handle     `json:"lease"`
	Reply  windows.Handle     `json:"reply"`
	Target app.ServiceHandoff `json:"target"`
}

type serviceReceiver struct {
	serviceOffer
	active atomic.Bool
	reply  *os.File
}

// Prove that the real WebView and Wails runtime start. Keep the application
// page, its binding calls, tray and automation dormant until commit.
func (r *serviceReceiver) assets(next http.Handler) http.Handler {
	if r == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/" && !r.active.Load() {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = io.WriteString(w, `<!doctype html><script type="module" src="/wails/runtime.js"></script>`)
			return
		}
		next.ServeHTTP(w, req)
	})
}

func (r *serviceReceiver) whenReady(ctx context.Context, desktop *application.App, session *app.Session, start func()) {
	if r == nil {
		start()
		return
	}
	win := desktop.Window.GetAll()[0]
	var once sync.Once
	win.OnWindowEvent(events.Common.WindowRuntimeReady, func(_ *application.WindowEvent) {
		once.Do(func() { go r.adopt(ctx, desktop, win, session, start) })
	})
}

func (r *serviceReceiver) adopt(ctx context.Context, desktop *application.App, win application.Window, s *app.Session, start func()) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	expire := context.AfterFunc(ctx, desktop.Quit)
	defer expire()
	confirm := func() error {
		check, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return s.ConfirmServiceHandoff(check, r.Target)
	}
	if !awaitServiceHandoff(os.Stdin, r.reply, confirm) {
		_ = r.reply.Close()
		desktop.Quit()
		return
	}
	r.active.Store(true)
	_ = r.reply.Close()
	_ = os.Stdin.Close()
	win.Reload()
	start()
}

func retryHandoffListener(ctx context.Context, listen func() error) {
	until, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for listen() != nil {
		select {
		case <-until.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func receiveServiceLease(in *os.File) (*serviceReceiver, *instance.Lock, error) {
	kind, err := windows.GetFileType(windows.Handle(in.Fd()))
	if err != nil || kind != windows.FILE_TYPE_PIPE {
		return nil, nil, errors.New("窗口交接请求必须通过继承的通道发送")
	}
	type result struct {
		r    *serviceReceiver
		lock *instance.Lock
		err  error
	}
	done := make(chan result, 1)
	go func() {
		r, lock, err := readServiceOffer(in, instance.AdoptLease)
		done <- result{r, lock, err}
	}()
	select {
	case reply := <-done:
		return reply.r, reply.lock, reply.err
	case <-time.After(8 * time.Second):
		return nil, nil, errors.New("窗口交接请求超时")
	}
}

func readServiceOffer(in io.Reader, adopt func(windows.Handle) (*instance.Lock, error)) (*serviceReceiver, *instance.Lock, error) {
	receiver := &serviceReceiver{}
	if err := json.NewDecoder(io.LimitReader(in, 2048)).Decode(&receiver.serviceOffer); err != nil {
		return nil, nil, err
	}
	kind, err := windows.GetFileType(receiver.Reply)
	if err != nil || kind != windows.FILE_TYPE_PIPE {
		return nil, nil, errors.New("窗口交接通道无效")
	}
	if err := windows.SetHandleInformation(receiver.Reply, windows.HANDLE_FLAG_INHERIT, 0); err != nil {
		return nil, nil, err
	}
	receiver.reply = os.NewFile(uintptr(receiver.Reply), "service-handoff-reply")
	lock, err := adopt(receiver.Lease)
	if err != nil {
		_ = receiver.reply.Close()
		return nil, nil, err
	}
	return receiver, lock, err
}

// The candidate is passive until its desktop, inherited lease, exact service
// instance and parent's proxy journal are all usable. EOF aborts the handoff.
func awaitServiceHandoff(input io.Reader, output io.Writer, adopt func() error) bool {
	if err := adopt(); err != nil {
		return false
	}
	if _, err := io.WriteString(output, handoffReady); err != nil {
		return false
	}
	if readHandoff(input, handoffContinue) != nil {
		return false
	}
	if err := adopt(); err != nil {
		return false
	}
	_, err := io.WriteString(output, handoffWaiting)
	return err == nil
}

func readHandoff(in io.Reader, expected string) error {
	data := make([]byte, len(expected))
	if _, err := io.ReadFull(in, data); err != nil || string(data) != expected {
		return errors.New("无法确认 Ferry 窗口交接")
	}
	return nil
}

type serviceChild struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	output io.ReadCloser
}

func startServiceChild(cmd *exec.Cmd, offer *serviceOffer) (*serviceChild, error) {
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, writer, err := os.Pipe()
	if err != nil {
		_ = input.Close()
		return nil, err
	}
	defer writer.Close()
	offer.Reply = windows.Handle(writer.Fd())
	cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(offer.Lease), syscall.Handle(offer.Reply)}}
	err = windows.SetHandleInformation(offer.Reply, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT)
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, err
	}
	return &serviceChild{cmd, input, output}, nil
}

func (c *serviceChild) exchange(ctx context.Context, send func() error, reply string) error {
	result := make(chan error, 1)
	go func() {
		err := send()
		if err == nil {
			err = readHandoff(c.output, reply)
		}
		result <- err
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *serviceChild) abort() error {
	// The child has no mutation rights before commit. Terminate the owned
	// candidate first so even a late acknowledgement cannot activate its GUI.
	err := c.cmd.Process.Kill()
	if errors.Is(err, os.ErrProcessDone) {
		err = nil
	}
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
		_ = c.input.Close()
		_ = c.output.Close()
		return nil
	case <-time.After(2 * time.Second):
		_ = c.input.Close()
		_ = c.output.Close()
		return errors.Join(errors.New("无法确认候选窗口已退出"), err)
	}
}

func (c *serviceChild) finish(commit bool) error {
	if !commit {
		return c.abort()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	send := func() error { _, err := io.WriteString(c.input, handoffContinue); return err }
	if err := c.exchange(ctx, send, handoffWaiting); err != nil {
		return errors.Join(err, c.abort())
	}
	_ = c.input.Close()
	_ = c.output.Close()
	if err := c.cmd.Process.Release(); err != nil {
		slog.Error("无法释放已接管窗口的进程句柄")
	}
	return nil
}

func makeServiceRestarter(executable string, lock *instance.Lock) app.ServiceRelauncher {
	return func(ctx context.Context, target app.ServiceHandoff) (func(bool) error, error) {
		lease, err := lock.DuplicateForChild()
		if err != nil {
			return nil, err
		}
		offer := serviceOffer{Lease: lease, Target: target}
		cmd := exec.Command(executable, "--after-service-install", "--service-handoff-v2")
		child, err := startServiceChild(cmd, &offer)
		_ = windows.CloseHandle(lease)
		if err != nil {
			return nil, err
		}
		readyCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		send := func() error { return json.NewEncoder(child.input).Encode(offer) }
		if err := child.exchange(readyCtx, send, handoffReady); err != nil {
			return nil, errors.Join(err, child.abort())
		}
		return child.finish, nil
	}
}
