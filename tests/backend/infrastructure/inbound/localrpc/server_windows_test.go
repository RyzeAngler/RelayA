//go:build windows

package localrpc_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/infrastructure/inbound/localrpc"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
	pkglocalrpc "github.com/relaya/relaya/src/backend/pkg/localrpc"
)

type windowsTestHandler struct{}

func (windowsTestHandler) Handle(_ context.Context, request localapi.Request) (any, *localapi.Error) {
	if request.Method != "profile.get" {
		return nil, &localapi.Error{Code: "METHOD_NOT_FOUND", Message: request.Method}
	}
	return map[string]string{"display_name": "Alice"}, nil
}

func TestServerAndClientExchangeJSONRPCOverNamedPipe(t *testing.T) {
	endpoint := fmt.Sprintf(`\\.\pipe\relaya-localrpc-%d`, time.Now().UnixNano())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := &localrpc.Server{Endpoint: endpoint, Handler: windowsTestHandler{}}
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.Serve(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	var result map[string]string
	request, err := localapi.NewRequest("1", "profile.get", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	for {
		err = (pkglocalrpc.Client{Endpoint: endpoint}).Call(context.Background(), request, &result)
		if err == nil {
			break
		}
		select {
		case serveErr := <-serverErr:
			t.Fatalf("Serve exited before named pipe became available: %v", serveErr)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("named pipe was not available: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if result["display_name"] != "Alice" {
		t.Fatalf("result = %#v", result)
	}

	cancel()
	select {
	case err := <-serverErr:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve error = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not stop after cancellation")
	}
}
