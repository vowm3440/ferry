package auxbridge

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"ferry/internal/spec"
)

func TestAllocateEndpointsUniqueAndAuthenticated(t *testing.T) {
	nodes := make([]spec.ParsedNode, 32)
	for i := range nodes {
		nodes[i].ID = strconv.Itoa(i)
	}
	list, byID, err := AllocateEndpoints(nodes)
	if err != nil || len(list) != len(nodes) || len(byID) != len(nodes) {
		t.Fatalf("allocation failed: %v", err)
	}
	ports := make(map[uint16]bool)
	secrets := make(map[string]bool)
	for i, ep := range list {
		if ep.NodeID != nodes[i].ID || byID[ep.NodeID] != ep || ep.Port == 0 || ports[ep.Port] {
			t.Fatalf("invalid mapping or duplicate port at %d", i)
		}
		ports[ep.Port] = true
		for _, value := range []string{ep.Username, ep.Password} {
			raw, err := base64.RawURLEncoding.DecodeString(value)
			if err != nil || len(raw) != 18 || secrets[value] {
				t.Fatalf("credential at %d must contain 144 fresh bits", i)
			}
			secrets[value] = true
		}
	}
}

func TestLockBinaryRejectsIncorrectDigestAndReleasesHandle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fixture.exe")
	body := []byte("fixture binary")
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	cfg := spec.XrayBridgeConfig{Enabled: true, BinaryPath: path, SHA256: strings.Repeat("0", 64)}
	if file, err := LockBinary(cfg); file != nil || err == nil || !strings.Contains(err.Error(), "SHA-256") || strings.Contains(err.Error(), path) {
		t.Fatalf("invalid digest not rejected safely: %v", err)
	}
	digest := sha256.Sum256(body)
	cfg.SHA256 = hex.EncodeToString(digest[:])
	file, err := LockBinary(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || !strings.EqualFold(file.FinalPath(), canonical) {
		t.Fatalf("wrong locked file %q", file.FinalPath())
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "aux-helper" {
		os.Exit(fakeBridge(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func fakeBridge(ports []string) int {
	if os.Getenv("GOMEMLIMIT") != "64MiB" || os.Getenv("GOGC") != "50" || os.Getenv("XRAY_LOCATION_ASSET") != "" || os.Getenv("FERRY_TEST_PRIVATE") != "" {
		return 1
	}
	if len(ports) == 0 {
		fmt.Fprint(os.Stderr, strings.Repeat("error: unstructured-auth-pin-value\n", 10000))
		fmt.Fprintln(os.Stderr, "connection refused unsafe-secret", strings.Repeat("x", 1<<20))
		fmt.Fprintln(os.Stderr, "no such host unsafe-secret")
		fmt.Fprintln(os.Stderr, "authentication failed unsafe-secret")
		fmt.Fprint(os.Stderr, "x509: certificate signed by unknown authority unsafe-secret")
		return 2
	}
	for _, port := range ports {
		listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", port))
		if err != nil {
			return 3
		}
		defer listener.Close()
	}
	time.Sleep(15 * time.Second)
	return 0
}

func startHelper(t *testing.T, endpoints ...Endpoint) *Process {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"aux-helper"}
	for _, ep := range endpoints {
		args = append(args, strconv.Itoa(int(ep.Port)))
	}
	proc, err := Launch(path, args, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := proc.Close(); err != nil {
			t.Error(err)
		}
	})
	return proc
}

func TestWaitReadyAndCloseAllReapEveryProcess(t *testing.T) {
	t.Setenv("FERRY_TEST_PRIVATE", "do-not-inherit")
	t.Setenv("XRAY_LOCATION_ASSET", "do-not-inherit")
	ep, _, err := AllocateEndpoints([]spec.ParsedNode{{ID: "a"}, {ID: "b"}, {ID: "c"}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := startHelper(t, ep[:2]...), startHelper(t, ep[2])
	if err := a.WaitReady(t.Context(), ep[:2]); err != nil {
		t.Fatal(err)
	}
	if err := b.WaitReady(t.Context(), ep[2:]); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := CloseAll([]*Process{a, nil, b}); err != nil {
				t.Error(err)
			}
			for _, p := range []*Process{a, b} {
				select {
				case <-p.Done():
				default:
					t.Error("CloseAll returned before child was reaped")
				}
			}
		})
	}
	wg.Wait()
}

func TestWaitReadyAbortsOnChildExitWithoutExposingStderr(t *testing.T) {
	proc := startHelper(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := proc.WaitReady(ctx, []Endpoint{{Port: 0}})
	if err == nil || ctx.Err() != nil || strings.Contains(err.Error(), "unsafe-secret") || !strings.Contains(err.Error(), "退出") {
		t.Fatalf("child exit not reported safely: %v", err)
	}
	if !strings.Contains(err.Error(), "DNS") || !strings.Contains(err.Error(), "鉴权") || !strings.Contains(err.Error(), "证书") || strings.Contains(err.Error(), "拒绝") || len(err.Error()) > 256 {
		t.Fatalf("expected only the last three sanitized diagnostics, got %v", err)
	}
	select {
	case <-proc.Done():
	default:
		t.Fatal("exit signal consumed by readiness probe")
	}
	var logs []string
	proc.Watch(t.Context(), func(message string, exited bool) {
		if strings.Contains(message, "unstructured-auth-pin-value") || strings.Contains(message, "unsafe-secret") {
			t.Fatal("child data exposed to the logging callback")
		}
		logs = append(logs, message)
	})
	if len(logs) < 2 || len(logs) > 5 || !strings.Contains(logs[len(logs)-1], "证书") {
		t.Fatalf("expected bounded diagnostic backlog and final exit detail, got %q", logs)
	}
}

func TestCloseAllPreservesEveryFailure(t *testing.T) {
	a, b := errors.New("first"), errors.New("last")
	err := CloseAll([]*Process{{closeErr: a}, nil, {closeErr: b}})
	if !errors.Is(err, a) || !errors.Is(err, b) {
		t.Fatalf("lost cleanup failure: %v", err)
	}
}

func TestDiagnosticBudgetStillDrainsAndPreservesExitDetail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Process{diagnostics: make(chan string, 4)}
		r, w := io.Pipe()
		go func() {
			p.drain(r)
			close(p.diagnostics)
		}()
		var count int
		var exit string
		go p.Watch(t.Context(), func(message string, exited bool) {
			if exited {
				exit = message
			} else {
				count++
			}
		})
		for i := range 70 {
			if _, err := io.WriteString(w, strings.Repeat("DNS lookup failed\n", 8)); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if i < 2 && count != (i+1)*4 {
				t.Fatalf("unexpected rate in window %d: %d reports", i, count)
			}
			time.Sleep(10 * time.Second)
		}
		if _, err := io.WriteString(w, "x509: private\n"); err != nil {
			t.Fatal(err)
		}
		w.Close()
		synctest.Wait()
		if count > 256 || !strings.Contains(exit, "证书") || strings.Contains(exit, "private") {
			t.Fatalf("expected bounded reports and clean final detail, got %d reports, exit %q", count, exit)
		}
	})
}

func TestRuntimeDiagnosticClassifiesOversizeUDPWithoutRawValues(t *testing.T) {
	for _, raw := range []string{"write udp: message too long", "WSAEMSGSIZE", "A message sent on a datagram socket was larger than the internal message buffer"} {
		msg := diagnostic([]byte(raw + " private-value"))
		if !strings.Contains(msg, "MTU") || strings.Contains(msg, "private-value") {
			t.Errorf("oversize UDP diagnostic: %q", msg)
		}
	}
}

func TestWaitReadyRequiresAllPortsAndHonorsCancellation(t *testing.T) {
	ep, _, err := AllocateEndpoints([]spec.ParsedNode{{ID: "a"}, {ID: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	proc := startHelper(t, ep[0])
	if err := proc.WaitReady(t.Context(), ep[:1]); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := proc.WaitReady(ctx, ep); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("missing port was ignored: %v", err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	if err := proc.WaitReady(ctx, ep[:1]); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation: %v", err)
	}
}
