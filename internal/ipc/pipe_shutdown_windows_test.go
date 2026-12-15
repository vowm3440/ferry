//go:build windows

package ipc

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestVerifiedServicePipeShutdownReturnsServerClosed(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pipe := randomTestPipe(t)
	verifier := &fakeVerifier{allowClient: true, allowServer: true}
	// Let the unprivileged test server create additional instances of its private pipe.
	ln, err := listenServicePipeSDDL(pipe, "D:P(A;;GA;;;"+currentUserSID(t)+")", verifier)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	server := &http.Server{
		ConnContext: ServiceConnContext,
		Handler:     RequireVerifiedPeerWithToken("", handler),
	}
	defer server.Close()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	// Complete a verified request so Serve is already running when Shutdown begins.
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return DialServicePipe(ctx, pipe, uint32(os.Getpid()), verifier)
		},
	}}
	defer client.CloseIdleConnections()
	resp, err := client.Get("http://ferry/v1/status")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("verified request failed: %s", resp.Status)
	}
	if err := server.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("Serve returned %v after Shutdown", err)
		}
	case <-ctx.Done():
		t.Fatal("Serve did not exit after Shutdown")
	}
}
