//go:build windows

package ipc

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestServiceDiagnosticUsesVerifiedRunningServiceAndOneReadOnlyRequest(t *testing.T) {
	gui := filepath.Join(t.TempDir(), "Ferry.exe")
	paths := InstallPaths{ServiceCorePath: filepath.Join(t.TempDir(), "ferry-core.exe")}
	hash := strings.Repeat("a", 64)
	auth := ClientAuth{GUIExePath: gui, GUIExeSHA256: hash, CoreExeSHA256: hash, Token: strings.Repeat("b", 64)}
	info := ServiceInfo{Installed: true, Running: true, PID: 27, BinaryPath: paths.ServiceCorePath}
	for _, tc := range []struct {
		name, payload string
		ok            bool
	}{
		{"zero", `{"status":"running","serviceMode":true,"coreInstanceId":"alpha","restartCount":0}`, true},
		{"old", `{"status":"running","serviceMode":true}`, false},
		{"counter absent", `{"status":"running","serviceMode":true,"coreInstanceId":"alpha"}`, false},
		{"counter null", `{"status":"running","serviceMode":true,"coreInstanceId":"alpha","restartCount":null}`, false},
		{"id absent", `{"status":"running","serviceMode":true,"restartCount":0}`, false},
		{"negative", `{"status":"running","serviceMode":true,"coreInstanceId":"alpha","restartCount":-1}`, false},
		{"user core", `{"status":"running","serviceMode":false,"coreInstanceId":"alpha","restartCount":0}`, false},
		{"stopped", `{"status":"stopped","serviceMode":true,"coreInstanceId":"alpha","restartCount":0}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v1/status" || r.Header.Get("Authorization") != "Bearer "+auth.Token {
					t.Errorf("unexpected diagnostic request %s %s", r.Method, r.URL.Path)
				}
				fmt.Fprint(w, tc.payload)
			}))
			defer server.Close()
			open := func(pid uint32, p InstallPaths, a ClientAuth) (*Client, error) {
				if pid != 27 || p.ServiceCorePath != paths.ServiceCorePath || a != auth {
					t.Fatal("incorrect peer verification inputs")
				}
				return NewClientWithDialer(a.Token, func(ctx context.Context) (net.Conn, error) {
					return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
				}), nil
			}
			result, err := readServiceDiagnostic(context.Background(), info, paths, auth, gui, hash, open)
			if (err == nil) != tc.ok {
				t.Fatalf("got %v, error %v", result, err)
			}
			if tc.ok && (result.ServicePID != 27 || result.RestartCount != 0 || result.CoreInstanceID != "alpha") {
				t.Fatalf("invalid diagnostic: %+v", result)
			}
		})
	}
	for _, tc := range []struct {
		info ServiceInfo
		auth ClientAuth
		hash string
	}{
		{ServiceInfo{}, auth, hash},
		{ServiceInfo{Installed: true, PID: 27}, auth, hash},
		{ServiceInfo{Installed: true, Running: true}, auth, hash},
		{ServiceInfo{Installed: true, Running: true, PID: 27, BinaryPath: gui}, auth, hash},
		{info, ClientAuth{Token: auth.Token, CoreExeSHA256: hash}, hash},
		{info, auth, ""},
		{info, auth, strings.Repeat("c", 64)},
	} {
		_, err := readServiceDiagnostic(context.Background(), tc.info, paths, tc.auth, gui, tc.hash, func(uint32, InstallPaths, ClientAuth) (*Client, error) {
			t.Fatal("opened a client despite incomplete or mismatched service identity")
			return nil, nil
		})
		if err == nil {
			t.Fatal("unsafe diagnostic succeeded")
		}
	}
}
