package localrpc_test

import (
	"context"
	"testing"

	"github.com/suxuan/suxuan/src/backend/infrastructure/inbound/localrpc"
	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
)

func TestRouterValidatesAndDispatchesMethods(t *testing.T) {
	router := localrpc.NewRouter()
	if err := router.Register("system.health", func(context.Context, localapi.Request) (any, *localapi.Error) {
		return map[string]bool{"ok": true}, nil
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}
	result, apiError := router.Handle(context.Background(), localapi.Request{JSONRPC: "2.0", Method: "system.health"})
	if apiError != nil {
		t.Fatalf("Handle error: %#v", apiError)
	}
	if !result.(map[string]bool)["ok"] {
		t.Fatal("health result is not ok")
	}
	_, apiError = router.Handle(context.Background(), localapi.Request{JSONRPC: "1.0", Method: "system.health"})
	if apiError == nil || apiError.Code != "INVALID_REQUEST" {
		t.Fatalf("invalid version error = %#v", apiError)
	}
	_, apiError = router.Handle(context.Background(), localapi.Request{JSONRPC: "2.0", Method: "unknown"})
	if apiError == nil || apiError.Code != "METHOD_NOT_FOUND" {
		t.Fatalf("unknown method error = %#v", apiError)
	}
}
