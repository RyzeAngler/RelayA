//go:build !windows

package localrpc_test

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	"github.com/suxuan/suxuan/src/backend/pkg/localrpc"
)

func TestLocalRPCValidatesProtocolAndIdentityBeforeDecodingResult(t *testing.T) {
	for _, response := range []string{
		`{"jsonrpc":"1.0","id":"request-1","result":{"large":100}}`,
		`{"jsonrpc":"2.0","id":"other-request","result":{"large":100}}`,
		`{"jsonrpc":"2.0","result":{"large":100}}`,
		`{"jsonrpc":"2.0","id":1,"result":{"large":100}}`,
	} {
		t.Run(response, func(t *testing.T) {
			client := responseClient(t, response)
			result := struct {
				Large int64 `json:"large"`
			}{Large: 42}
			err := client.Call(t.Context(), rpcRequest(t), &result)
			if err == nil || result.Large != 42 {
				t.Fatalf("invalid response accepted: result=%+v err=%v", result, err)
			}
		})
	}
}

func TestLocalRPCPreservesInt64AndAllowsDiscardingSuccessfulResult(t *testing.T) {
	const response = `{"jsonrpc":"2.0","id":"request-1","result":{"large":9007199254740993}}`
	result := struct {
		Large int64 `json:"large"`
	}{}
	if err := responseClient(t, response).Call(t.Context(), rpcRequest(t), &result); err != nil || result.Large != 9007199254740993 {
		t.Fatalf("integer precision lost: result=%+v err=%v", result, err)
	}
	if err := responseClient(t, response).Call(t.Context(), rpcRequest(t), nil); err != nil {
		t.Fatalf("discard result: %v", err)
	}
	err := responseClient(t, `{"jsonrpc":"2.0","id":"request-1","error":{"code":"DENIED","message":"not allowed"}}`).Call(t.Context(), rpcRequest(t), nil)
	if err == nil || !strings.Contains(err.Error(), "DENIED: not allowed") {
		t.Fatalf("discarded RPC error: %v", err)
	}
}

func rpcRequest(t *testing.T) localapi.Request {
	t.Helper()
	r, err := localapi.NewRequest("request-1", "system.health", nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func responseClient(t *testing.T, response string) localrpc.Client {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rpc-contract-")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(dir, "rpc.sock")
	listener, err := net.Listen("unix", endpoint)
	if err != nil {
		os.RemoveAll(dir)
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		if err := connection.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
			t.Error(err)
			return
		}
		var request localapi.Request
		if err := json.NewDecoder(bufio.NewReader(connection)).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		if _, err := connection.Write([]byte(response + "\n")); err != nil {
			t.Error(err)
		}
	}()
	t.Cleanup(func() {
		listener.Close()
		<-done
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	return localrpc.Client{Endpoint: endpoint}
}
