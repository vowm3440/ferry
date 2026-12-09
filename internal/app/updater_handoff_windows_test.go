//go:build windows

package app

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"ferry/internal/wintrust"
)

func TestInstallDeadlineRetainsGuardDecision(t *testing.T) {
	for _, outcome := range []string{"accepted", "declined"} {
		t.Run(outcome, func(t *testing.T) {
			stage := filepath.Join(t.TempDir(), "updates")
			dir, err := wintrust.PrivateStageDirectory(stage, true)
			if err != nil {
				t.Fatal(err)
			}
			dir.Close()
			payload := []byte("signed fixture, never executed")
			manifest := guardFixtureManifest(t, payload)
			path := filepath.Join(stage, stagedFilename(manifest))
			if err := os.WriteFile(path, payload, 0600); err != nil {
				t.Fatal(err)
			}
			s := NewSession(nil)
			s.updater.staged = &stagedUpdate{path, manifest}

			input, request := io.Pipe()
			reply, output := io.Pipe()
			defer input.Close()
			defer request.Close()
			defer reply.Close()
			defer output.Close()
			child := guardChild{
				request: request, reply: reply,
				abort: func() { _ = output.Close() },
				reap:  func() { _ = request.Close(); _ = reply.Close() },
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var attempts atomic.Int32
			quit, failed := make(chan struct{}, 1), make(chan struct{}, 1)
			s.SetEmitter(func(name string, value any) {
				if name == "update:state" && value.(UpdateState).Phase == "error" {
					failed <- struct{}{}
				}
			})
			s.SetUpdateInstaller(func(string) (bool, error) {
				if attempts.Add(1) > 1 {
					return false, errors.New("another installer was launched")
				}
				err := child.handoff(ctx, guardRequest{})
				return err == nil, err
			}, func() { quit <- struct{}{} })

			result := make(chan error, 1)
			go func() { result <- s.System().InstallUpdate(ctx) }()
			fromGUI := bufio.NewReader(input)
			if _, err := fromGUI.ReadBytes('\n'); err != nil {
				t.Fatal(err)
			}
			if _, err := output.Write([]byte{'R'}); err != nil {
				t.Fatal(err)
			}
			if err := readGuardByte(fromGUI, 'G'); err != nil {
				t.Fatal(err)
			}
			cancel()
			select {
			case err := <-result:
				if err == nil {
					t.Fatal("GUI reported success before the guard replied")
				}
			case <-time.After(time.Second):
				t.Fatal("install still blocked on the guard after caller cancellation")
			}
			state, _ := s.Update().GetState(t.Context())
			if state.Phase != "installing" {
				t.Fatalf("lost custody of pending installation, phase %q", state.Phase)
			}
			if err := s.System().InstallUpdate(t.Context()); err == nil || attempts.Load() != 1 {
				t.Fatal("a second install was admitted while the first decision was pending")
			}
			if _, err := s.System().CheckUpdate(t.Context(), "stable"); !errors.Is(err, errInstallerPending) {
				t.Fatalf("a check replaced the pending update state: %v", err)
			}
			if err := s.System().ApplyUpdate(t.Context()); !errors.Is(err, errInstallerPending) {
				t.Fatalf("a download replaced the pending update state: %v", err)
			}

			if outcome == "accepted" {
				if _, err := output.Write([]byte{'L'}); err != nil {
					t.Fatal(err)
				}
				select {
				case <-quit:
				case <-time.After(time.Second):
					t.Fatal("late successful launch did not release the GUI")
				}
				if err := s.System().InstallUpdate(t.Context()); err == nil || attempts.Load() != 1 {
					t.Fatal("the accepted installer remained available for launch")
				}
			} else {
				output.Close()
				select {
				case <-failed:
				case <-time.After(time.Second):
					t.Fatal("late failure did not restore retryability")
				}
				select {
				case <-quit:
					t.Fatal("GUI quit after a declined launch")
				default:
				}
				s.SetUpdateInstaller(func(string) (bool, error) { return false, nil }, nil)
				if err := s.System().InstallUpdate(t.Context()); err != nil {
					t.Fatalf("retry after decline failed: %v", err)
				}
			}
		})
	}
}

func TestGuardBoundsReadyWaitAndReaping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reply, output := io.Pipe()
		defer reply.Close()
		var aborted atomic.Bool
		releaseReaper := make(chan struct{})
		defer close(releaseReaper)
		child := guardChild{
			request: io.Discard, reply: reply,
			abort: func() {
				aborted.Store(true)
				_ = output.Close()
			},
			reap: func() { <-releaseReaper },
		}
		err := child.handoff(context.Background(), guardRequest{})
		if !errors.Is(err, context.DeadlineExceeded) || !aborted.Load() {
			t.Fatalf("unready guard survived its deadline: %v", err)
		}
	})
}

func TestGuardBoundsLaunchWaitWithoutCallerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reply, output := io.Pipe()
		defer reply.Close()
		defer output.Close()
		sendResult := make(chan struct{})
		var aborted atomic.Bool
		child := guardChild{
			request: io.Discard, reply: reply,
			abort: func() { aborted.Store(true) },
			reap:  func() {},
		}
		go func() {
			_, _ = output.Write([]byte{'R'})
			<-sendResult
			_, _ = output.Write([]byte{'L'})
		}()
		var pending *pendingUpdateLaunch
		err := child.handoff(context.Background(), guardRequest{})
		close(sendResult)
		if !errors.As(err, &pending) {
			t.Fatalf("unanswered launch did not return a pending decision: %v", err)
		}
		if err := <-pending.decision; err != nil || aborted.Load() {
			t.Fatalf("lost authorized guard after its deadline: %v", err)
		}
	})
}
