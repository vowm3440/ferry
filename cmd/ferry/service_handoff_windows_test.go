//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"ferry/internal/instance"
	"golang.org/x/sys/windows"
)

func TestHandoffUsesPrivateInheritedReplyAndLeaseInTestProcess(t *testing.T) {
	if os.Getenv("FERRY_SERVICE_HANDOFF_FIXTURE") == "1" {
		receiver, _, err := readServiceOffer(os.Stdin, func(lease windows.Handle) (*instance.Lock, error) {
			return nil, windows.SetEvent(lease)
		})
		if err != nil {
			t.Fatal(err)
		}
		defer receiver.reply.Close()
		if !awaitServiceHandoff(os.Stdin, receiver.reply, func() error { return nil }) {
			t.Fatal("fixture aborted")
		}
		return
	}
	lease, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(lease)
	if err := windows.SetHandleInformation(lease, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHandoffUsesPrivateInheritedReplyAndLeaseInTestProcess$")
	cmd.Env = append(os.Environ(), "FERRY_SERVICE_HANDOFF_FIXTURE=1")
	offer := serviceOffer{Lease: lease}
	child, err := startServiceChild(cmd, &offer)
	if err != nil {
		t.Fatal(err)
	}
	witness, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(cmd.Process.Pid))
	if err != nil {
		child.abort()
		t.Fatal(err)
	}
	defer windows.CloseHandle(witness)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := child.exchange(ctx, func() error { return json.NewEncoder(child.input).Encode(offer) }, handoffReady); err != nil {
		child.abort()
		t.Fatal(err)
	}
	if state, err := windows.WaitForSingleObject(lease, 0); err != nil || state != windows.WAIT_OBJECT_0 {
		child.abort()
		t.Fatal("child did not receive the supplied lease")
	}
	if err := child.finish(true); err != nil {
		t.Fatal(err)
	}
	if state, err := windows.WaitForSingleObject(witness, 5000); err != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatal("fixture did not exit")
	}
}

func TestCandidateHandoffCannotAnnounceFailedAdoption(t *testing.T) {
	in, decision := io.Pipe()
	ack, output := io.Pipe()
	defer decision.Close()
	done := make(chan bool, 1)
	go func() {
		done <- awaitServiceHandoff(in, output, func() error { return errors.New("candidate cannot adopt") })
		output.Close()
	}()
	if err := readHandoff(ack, handoffReady); err == nil {
		t.Fatal("announced ready after adoption failed")
	}
	if <-done {
		t.Fatal("became active after admission failure")
	}
}

func TestPrivateServiceGUIHandoffWaitsForCommitOrAborts(t *testing.T) {
	for _, commit := range []bool{true, false} {
		in, decision := io.Pipe()
		ack, output := io.Pipe()
		done := make(chan bool, 1)
		go func() { done <- awaitServiceHandoff(in, output, func() error { return nil }) }()
		if err := readHandoff(ack, handoffReady); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
			t.Fatal("GUI advanced before transaction decision")
		default:
		}
		if commit {
			if _, err := io.WriteString(decision, handoffContinue); err != nil {
				t.Fatal(err)
			}
			if err := readHandoff(ack, handoffWaiting); err != nil {
				t.Fatal(err)
			}
		}
		_ = decision.Close()
		if got := <-done; got != commit {
			t.Fatalf("GUI launch=%v, commit=%v", got, commit)
		}
		_ = in.Close()
		_ = ack.Close()
		_ = output.Close()
	}
}
