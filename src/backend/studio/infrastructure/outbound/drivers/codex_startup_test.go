//go:build !windows

package drivers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func codexStartupSocket(t *testing.T) string {
	t.Helper()
	// t.TempDir may exceed the macOS socket path limit.
	dir, err := os.MkdirTemp("/tmp", "sx-start-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "server")
}

func TestCodexDialDuringColdStart(t *testing.T) {
	t.Parallel()
	app := &codexApp{socket: codexStartupSocket(t)}
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	connected := make(chan error, 1)
	go func() {
		conn, err := app.dial(ctx)
		if err == nil {
			conn.CloseNow()
		}
		connected <- err
	}()
	// The reported process did not bind the socket until after the old 8s cutoff.
	select {
	case err := <-connected:
		t.Fatalf("connection ended before socket creation: %v", err)
	case <-time.After(9 * time.Second):
	}
	listener, err := net.Listen("unix", app.socket)
	if err != nil {
		t.Fatal(err)
	}
	server := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err == nil {
			defer conn.CloseNow()
			<-conn.CloseRead(r.Context()).Done()
		}
	})}
	go server.Serve(listener)
	defer server.Close()
	if err := <-connected; err != nil {
		t.Fatal(err)
	}
}

func TestCodexStartupHonorsCallerDeadlineAndProcessExit(t *testing.T) {
	app := &codexApp{socket: codexStartupSocket(t)}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := app.dial(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected caller deadline; got %v", err)
	}
	app.exitErr = errors.New("Codex configuration rejected")
	app.done = make(chan struct{})
	close(app.done)
	if _, err := app.dial(t.Context()); !errors.Is(err, app.exitErr) {
		t.Fatalf("process exit diagnostic lost: %v", err)
	}
}
