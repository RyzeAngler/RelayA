//go:build unix

package localrpc

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	clientrpc "github.com/suxuan/suxuan/src/backend/pkg/localrpc"
)

type shutdownHandler func(context.Context, localapi.Request) (any, *localapi.Error)

func (h shutdownHandler) Handle(ctx context.Context, request localapi.Request) (any, *localapi.Error) {
	return h(ctx, request)
}

type shutdownFixture struct {
	endpoint string
	cancel   context.CancelFunc
	done     chan struct{}
	err      error
}

func startShutdownFixture(t *testing.T, handler shutdownHandler) *shutdownFixture {
	t.Helper()
	directory, err := os.MkdirTemp("/tmp", "ra-hub-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	f := &shutdownFixture{endpoint: filepath.Join(directory, "hub.sock"), cancel: cancel, done: make(chan struct{})}
	go func() {
		f.err = (&Server{Endpoint: f.endpoint, Handler: handler}).Serve(ctx)
		close(f.done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-f.done:
		case <-time.After(5 * time.Second):
			t.Error("Hub IPC cleanup did not join handlers")
		}
		if err := os.RemoveAll(directory); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (f *shutdownFixture) connect(t *testing.T) net.Conn {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		connection, err := net.Dial("unix", f.endpoint)
		if err == nil {
			t.Cleanup(func() { _ = connection.Close() })
			return connection
		}
		select {
		case <-f.done:
			t.Fatalf("Hub IPC exited before accepting connections: %v", f.err)
		default:
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("Hub IPC did not start")
	return nil
}

func TestHubRPCShutdownJoinsAdmittedHandlerAndClosesPartialIdleConnections(t *testing.T) {
	entered, cancelled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	f := startShutdownFixture(t, func(ctx context.Context, _ localapi.Request) (any, *localapi.Error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		<-release
		return map[string]string{"status": "cleaned"}, nil
	})
	active, idle := f.connect(t), f.connect(t)
	if _, err := io.WriteString(idle, `{"jsonrpc":`); err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(active).Encode(localapi.Request{JSONRPC: "2.0", ID: "blocked", Method: "fixture"}); err != nil {
		t.Fatal(err)
	}
	waitShutdownSignal(t, entered)
	f.cancel()
	waitShutdownSignal(t, cancelled)
	if err := idle.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := idle.Read(make([]byte, 1)); err == nil || os.IsTimeout(err) {
		t.Fatalf("partial idle connection was not closed by cancellation: %v", err)
	}
	select {
	case <-f.done:
		t.Fatal("Hub IPC returned while an admitted handler still owned resources")
	case <-time.After(30 * time.Millisecond):
	}
	release <- struct{}{}
	waitShutdownSignal(t, f.done)
}

func TestHubRPCShutdownAcknowledgesAnAdmittedRequestBeforeJoining(t *testing.T) {
	var shutdown atomic.Value
	f := startShutdownFixture(t, func(_ context.Context, _ localapi.Request) (any, *localapi.Error) {
		shutdown.Load().(context.CancelFunc)()
		return map[string]string{"status": "shutting_down"}, nil
	})
	shutdown.Store(f.cancel)
	// Establish readiness without issuing a request or creating a model session.
	connection := f.connect(t)
	if err := connection.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	request, err := localapi.NewRequest("shutdown", "system.shutdown", nil)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Status string }
	if err := (clientrpc.Client{Endpoint: f.endpoint}).Call(ctx, request, &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "shutting_down" {
		t.Fatalf("shutdown response was dropped: %+v", result)
	}
	waitShutdownSignal(t, f.done)
}

func waitShutdownSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("controlled shutdown boundary was not reached")
	}
}
