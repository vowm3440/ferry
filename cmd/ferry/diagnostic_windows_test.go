//go:build windows

package main

import (
	"testing"

	"ferry/internal/ipc"
)

func TestStateEventPublishesReplacementBetweenRunningPolls(t *testing.T) {
	before := ipc.State{Status: "running", Mode: "rule", CoreInstanceID: "first", RestartCount: 2}
	next := before
	next.CoreInstanceID = "second"
	if !stateChanged(next, before) {
		t.Fatal("new running instance was hidden from the frontend")
	}
	next = before
	next.RestartCount++
	if !stateChanged(next, before) {
		t.Fatal("changed restart count was hidden from the frontend")
	}
	next = before
	next.UptimeMs++
	if stateChanged(next, before) {
		t.Fatal("unchanged identity triggered a state event")
	}
}
