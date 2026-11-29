package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSubscriptionRefreshAppliesValidNodesAndReportsPartialSkips(t *testing.T) {
	body := "socks5://127.0.0.1:1080#one\nsocks5://127.0.0.1:1081#two"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
	defer server.Close()
	s, _ := emptySession()
	ctx := context.Background()
	sub, err := s.Subs().AddFromURL(ctx, "partial", server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	body = "socks5://127.0.0.1:1080#one\nunsupported://127.0.0.1:1081#two"
	if err = s.Subs().Update(ctx, sub.ID); err != nil {
		t.Fatalf("partial refresh with valid nodes should succeed: %v", err)
	}
	list, _ := s.Subs().List(ctx)
	if list[0].NodeCount != 1 || list[0].Status != "ok" || len(list[0].Skipped) != 1 {
		t.Fatalf("expected updated subscription with 1 node and 1 skipped detail: %+v", list)
	}
	body = "unsupported://127.0.0.1:1081#two"
	if err = s.Subs().Update(ctx, sub.ID); err == nil {
		t.Fatal("all-unsupported refresh must fail and keep previous usable nodes")
	}
	list, _ = s.Subs().List(ctx)
	if list[0].NodeCount != 1 || list[0].Status != "error" {
		t.Fatalf("last good subscription lost: %+v", list)
	}
}
