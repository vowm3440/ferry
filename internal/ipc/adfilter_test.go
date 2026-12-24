package ipc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ferry/internal/telemetry"
)

type adFilterTestBackend struct {
	testBackend
	previewContent string
	previewCalls   int
}

func (*adFilterTestBackend) AdFilterSnapshot(context.Context) (telemetry.AdFilterSnapshot, error) {
	return telemetry.AdFilterSnapshot{Mode: "optimal", DNSBlocked: 3, TotalBlocked: 3}, nil
}

func (b *adFilterTestBackend) PreviewAdList(_ context.Context, content string) (telemetry.AdListImportPreview, error) {
	b.previewContent = content
	b.previewCalls++
	return telemetry.AdListImportPreview{BlockImported: 1, BlockDomains: []string{"ads.example"}}, nil
}

type rewriteRoundTripper struct {
	base   http.RoundTripper
	target string
}

func (r rewriteRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.URL.Scheme = "http"
	copy.URL.Host = r.target
	return r.base.RoundTrip(copy)
}

func TestAdFilterSnapshotIsAvailableThroughAuthenticatedIPC(t *testing.T) {
	token := strings.Repeat("a", 64)
	backend := &adFilterTestBackend{}
	server := httptest.NewServer(NewHandler(token, backend))
	defer server.Close()
	transport := rewriteRoundTripper{base: server.Client().Transport, target: strings.TrimPrefix(server.URL, "http://")}
	client := &Client{http: &http.Client{Transport: transport}, token: token}
	snapshot, err := client.AdFilterSnapshot(context.Background())
	if err != nil || snapshot.Mode != "optimal" || snapshot.TotalBlocked != 3 {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
}

func TestAdListPreviewUsesAuthenticatedIPCAndBodyLimit(t *testing.T) {
	token := strings.Repeat("b", 64)
	backend := &adFilterTestBackend{}
	server := httptest.NewServer(NewHandler(token, backend))
	defer server.Close()
	transport := rewriteRoundTripper{base: server.Client().Transport, target: strings.TrimPrefix(server.URL, "http://")}
	client := &Client{http: &http.Client{Transport: transport}, token: token}
	preview, err := client.PreviewAdList(context.Background(), "||ads.example^")
	if err != nil || preview.BlockImported != 1 || backend.previewContent != "||ads.example^" {
		t.Fatalf("preview=%+v content=%q err=%v", preview, backend.previewContent, err)
	}
	if _, err := client.PreviewAdList(context.Background(), strings.Repeat("x", MaxBodySize)); err == nil {
		t.Fatal("oversized preview request accepted")
	}
	if backend.previewCalls != 1 {
		t.Fatalf("backend received %d preview calls", backend.previewCalls)
	}
	client.token = strings.Repeat("c", 64)
	if _, err := client.PreviewAdList(context.Background(), "||blocked.example^"); err == nil {
		t.Fatal("unauthorized preview request accepted")
	}
}
