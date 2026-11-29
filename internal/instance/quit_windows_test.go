//go:build windows

package instance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"testing"
	"time"
)

func TestSTB7ForwardQuitDeliversQuitToken(t *testing.T) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	pipe := `\\.\pipe\ferry-quit-test-` + hex.EncodeToString(raw[:])
	_, sid, err := deepLinkPipeName()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan string, 1)
	if err := listenDeepLinksPipe(ctx, pipe, sid, func(token string) {
		got <- token
	}); err != nil {
		t.Fatalf("listenDeepLinksPipe failed: %v", err)
	}
	if err := forwardDeepLinkPipe(ctx, pipe, QuitToken); err != nil {
		t.Fatalf("forwardDeepLinkPipe(QuitToken) failed: %v", err)
	}
	select {
	case token := <-got:
		if token != QuitToken {
			t.Fatalf("expected QuitToken %q, got %q", QuitToken, token)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for QuitToken")
	}
}
