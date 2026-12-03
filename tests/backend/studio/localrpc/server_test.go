//go:build unix

package localrpc_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	pkglocalrpc "github.com/suxuan/suxuan/src/backend/pkg/localrpc"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/localrpc"
)

type healthChecker struct{}

func (healthChecker) CheckHealth(context.Context) error { return nil }

func startServer(t *testing.T) (string, <-chan error) {
	t.Helper()
	directory, err := os.MkdirTemp("/tmp", "studio-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(directory); err != nil {
			t.Error(err)
		}
	})
	endpoint := filepath.Join(directory, "studio.sock")
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	server, err := localrpc.New(endpoint, healthChecker{}, cancel, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- server.Serve(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(endpoint); err == nil {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("IPC exited before readiness: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("IPC did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return endpoint, result
}

func TestStudioIPCHealthShutdownAndIdleConnectionCleanup(t *testing.T) {
	endpoint, serverResult := startServer(t)
	info, err := os.Stat(endpoint)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("private socket permissions: %v, %v", info, err)
	}
	client := pkglocalrpc.Client{Endpoint: endpoint}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	health, err := localapi.NewRequest("health", "system.health", nil)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]string
	if err := client.Call(ctx, health, &result); err != nil {
		t.Fatal(err)
	}
	if result["status"] != "ok" || result["service"] != "suxuan-studio" {
		t.Fatalf("health = %#v", result)
	}
	idle, err := net.Dial("unix", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := idle.Close(); err != nil {
			t.Error(err)
		}
	}()
	shutdown, err := localapi.NewRequest("shutdown", "system.shutdown", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Call(ctx, shutdown, &result); err != nil {
		t.Fatalf("shutdown response must arrive before cancellation: %v", err)
	}
	if result["status"] != "shutting_down" {
		t.Fatalf("shutdown = %#v", result)
	}
	select {
	case err := <-serverResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("IPC failed to stop with an idle connection")
	}
	if err := idle.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := idle.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("idle connection remained open: %v", err)
	}
	if _, err := os.Stat(endpoint); !os.IsNotExist(err) {
		t.Fatalf("owned socket not removed after close: %v", err)
	}
}

func TestStudioIPCRejectsUnknownMethod(t *testing.T) {
	endpoint, _ := startServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	request, err := localapi.NewRequest("unknown", "room.create", nil)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	err = (pkglocalrpc.Client{Endpoint: endpoint}).Call(ctx, request, &result)
	if err == nil || err.Error() != "localrpc METHOD_NOT_FOUND: unknown studio method" {
		t.Fatalf("unknown method = %v", err)
	}
}

func TestStudioIPCDoesNotReplaceLiveEndpointOrRegularFile(t *testing.T) {
	endpoint, _ := startServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server, err := localrpc.New(endpoint, healthChecker{}, cancel, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Serve(ctx); err == nil {
		t.Fatal("second IPC server replaced live endpoint")
	}
	ctx, timeout := context.WithTimeout(ctx, time.Second)
	defer timeout()
	request, err := localapi.NewRequest("check", "system.health", nil)
	if err != nil {
		t.Fatal(err)
	}
	var result any
	if err := (pkglocalrpc.Client{Endpoint: endpoint}).Call(ctx, request, &result); err != nil {
		t.Fatalf("first server damaged: %v", err)
	}
	file := filepath.Join(filepath.Dir(endpoint), "regular")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	server, err = localrpc.New(file, healthChecker{}, cancel, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Serve(ctx); err == nil {
		t.Fatal("IPC server replaced a regular file")
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "keep" {
		t.Fatal(fmt.Sprintf("file damaged: %q, %v", data, err))
	}
}
