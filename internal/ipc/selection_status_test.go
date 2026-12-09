package ipc

import (
	"context"
	"strings"
	"testing"
)

type selectedBackend struct{ testBackend }

func (*selectedBackend) CurrentSelections(context.Context) (map[string]string, error) {
	return map[string]string{"office": "current-node"}, nil
}

func TestAuthenticatedSelectionStatusFromActiveCore(t *testing.T) {
	token := strings.Repeat("b", 64)
	handler := NewHandler(token, &selectedBackend{})
	if denied := request(handler, "GET", "/v1/selections", "", ""); denied.Code != 401 {
		t.Fatal("selection snapshot accessible without authentication")
	}
	ok := request(handler, "GET", "/v1/selections", token, "")
	if ok.Code != 200 || !strings.Contains(ok.Body.String(), `"office":"current-node"`) {
		t.Fatalf("live selector response: %d %s", ok.Code, ok.Body.String())
	}
}
