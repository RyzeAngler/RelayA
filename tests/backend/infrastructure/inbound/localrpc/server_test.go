//go:build unix

package localrpc_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/infrastructure/inbound/localrpc"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
	pkglocalrpc "github.com/relaya/relaya/src/backend/pkg/localrpc"
)

type testHandler struct{}

func (testHandler) Handle(_ context.Context, request localapi.Request) (any, *localapi.Error) {
	if request.Method == "system.health" {
		return map[string]string{"status": "ok"}, nil
	}
	if request.Method != "profile.get" {
		return nil, &localapi.Error{Code: "METHOD_NOT_FOUND", Message: request.Method}
	}
	return map[string]string{"display_name": "Alice"}, nil
}

func TestSecondServerCannotUnlinkRunningUnixEndpoint(t *testing.T) {
	endpoint := fmt.Sprintf("/tmp/relaya-localrpc-conflict-%d.sock", os.Getpid())
	_ = os.Remove(endpoint)
	t.Cleanup(func() { _ = os.Remove(endpoint) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := &localrpc.Server{Endpoint: endpoint, Handler: testHandler{}}
	firstErr := make(chan error, 1)
	go func() { firstErr <- first.Serve(ctx) }()
	waitForEndpoint(t, endpoint, firstErr)

	second := &localrpc.Server{Endpoint: endpoint, Handler: testHandler{}}
	secondErr := make(chan error, 1)
	go func() { secondErr <- second.Serve(context.Background()) }()
	select {
	case err := <-secondErr:
		if err == nil || !strings.Contains(err.Error(), "HUB_ALREADY_RUNNING") {
			t.Fatalf("second Serve error = %v, want HUB_ALREADY_RUNNING", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second Serve did not reject the occupied endpoint")
	}
	cancel()
	select {
	case <-firstErr:
	case <-time.After(2 * time.Second):
		t.Fatal("first Serve did not stop")
	}
}

func waitForEndpoint(t *testing.T, endpoint string, serverErr <-chan error) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(endpoint); err == nil {
			return
		}
		select {
		case err := <-serverErr:
			if strings.Contains(err.Error(), "operation not permitted") {
				t.Skipf("sandbox does not allow Unix sockets: %v", err)
			}
			t.Fatalf("Serve exited before socket creation: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("localrpc socket was not created")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestServerAndClientExchangeJSONRPCOverUnixSocket(t *testing.T) {
	endpoint := fmt.Sprintf("/tmp/relaya-localrpc-%d.sock", os.Getpid())
	_ = os.Remove(endpoint)
	t.Cleanup(func() { _ = os.Remove(endpoint) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := &localrpc.Server{Endpoint: endpoint, Handler: testHandler{}}
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.Serve(ctx) }()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(endpoint); err == nil {
			info, statErr := os.Stat(endpoint)
			if statErr != nil {
				t.Fatalf("stat localrpc socket: %v", statErr)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Fatalf("localrpc socket permissions = %o, want 600", got)
			}
			break
		}
		select {
		case err := <-serverErr:
			if strings.Contains(err.Error(), "operation not permitted") {
				t.Skipf("sandbox does not allow Unix sockets: %v", err)
			}
			t.Fatalf("Serve exited before socket creation: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("localrpc socket was not created")
		}
		time.Sleep(5 * time.Millisecond)
	}

	request, err := localapi.NewRequest("1", "profile.get", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	var result map[string]string
	if err := (pkglocalrpc.Client{Endpoint: endpoint}).Call(context.Background(), request, &result); err != nil {
		t.Fatalf("Call: %v", err)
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

	if _, err := net.DialTimeout("unix", endpoint, 50*time.Millisecond); err == nil {
		t.Fatal("localrpc socket still accepts connections after shutdown")
	}
}
