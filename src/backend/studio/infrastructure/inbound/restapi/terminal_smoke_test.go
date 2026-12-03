//go:build darwin || linux

package restapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/terminal"
)

type smokeTerminalTarget struct {
	directory string
	views     atomic.Int32
}

func (target *smokeTerminalTarget) AcquireTerminal(context.Context, string) (application.TerminalTarget, func() error, error) {
	target.views.Add(1)
	return application.TerminalTarget{Agent: chatroom.RoomAgent{ProviderSessionID: "smoke"}}, func() error {
		target.views.Add(-1)
		return nil
	}, nil
}

func (target *smokeTerminalTarget) ResolveTerminal(context.Context, application.TerminalTarget) (application.TerminalCommand, error) {
	return application.TerminalCommand{Executable: "/bin/sh", Directory: target.directory,
		Args:        []string{"-c", `printf 'READY\n'; read value; printf 'VALUE=%s TOKEN=%s\n' "$value" "${SUXUAN_STUDIO_API_TOKEN-unset}"; stty size; exit 7`},
		Environment: []string{"SUXUAN_STUDIO_API_TOKEN=private", "PATH=/usr/bin:/bin"}}, nil
}

func startTerminalSmokeServer(t *testing.T) (*httptest.Server, *smokeTerminalTarget) {
	t.Helper()
	target := &smokeTerminalTarget{directory: t.TempDir()}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	manager, err := application.NewTerminalSessionManager(target, target, terminal.Launcher{}, logger)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	httpServer := httptest.NewUnstartedServer(mux)
	server := &Server{runtime: Runtime{Terminals: manager}, config: Config{Logger: logger, AllowedOrigin: "http://127.0.0.1:18301", Token: "fixture", Address: httpServer.Listener.Addr().String()}}
	server.registerTerminalRoutes(mux)
	httpServer.Config.Handler = server.hostMiddleware(server.authMiddleware(mux, mux))
	httpServer.Start()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := manager.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		httpServer.Close()
	})
	return httpServer, target
}

func openSmokeTerminal(t *testing.T, server *httptest.Server, status int) application.TerminalOpened {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/api/studio/v1/room-agents/agent/terminal", strings.NewReader(`{"cols":100,"rows":30}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer fixture")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != status {
		t.Fatalf("open status: %d, want %d", response.StatusCode, status)
	}
	var envelope struct{ Data application.TerminalOpened }
	if status == http.StatusCreated {
		if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
			t.Fatal(err)
		}
	}
	return envelope.Data
}

func dialSmokeSocket(t *testing.T, ctx context.Context, endpoint, origin string, status int) *websocket.Conn {
	t.Helper()
	conn, response, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
	if response == nil || response.StatusCode != status || (err != nil) != (status != 101) {
		t.Fatalf("WebSocket response = %v, error = %v; want status %d", response, err, status)
	}
	if conn != nil {
		t.Cleanup(func() { _ = conn.CloseNow() })
	} else {
		defer response.Body.Close()
	}
	return conn
}

func TestTerminalLoopbackRealPTY(t *testing.T) {
	server, target := startTerminalSmokeServer(t)
	opened := openSmokeTerminal(t, server, http.StatusCreated)
	other := openSmokeTerminal(t, server, http.StatusCreated)
	if other.ID == opened.ID {
		t.Fatal("two independent viewer tickets share an ID")
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, server.URL+"/api/studio/v1/terminals/"+other.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer fixture")
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || target.views.Load() != 1 {
		t.Fatalf("closing second viewer affected the first: status=%d viewers=%d", resp.StatusCode, target.views.Load())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + opened.Path
	dialSmokeSocket(t, ctx, endpoint, "https://invalid.example", http.StatusForbidden)
	conn := dialSmokeSocket(t, ctx, endpoint, "http://127.0.0.1:18301", 101)
	dialSmokeSocket(t, ctx, endpoint, "http://127.0.0.1:18301", http.StatusUnauthorized)
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":112,"rows":34}`)); err != nil {
		t.Fatal(err)
	}
	if err := conn.Write(ctx, websocket.MessageBinary, []byte("from-pty\r")); err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for {
		kind, payload, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == websocket.MessageBinary {
			output.Write(payload)
			continue
		}
		var event terminalEvent
		if err := json.Unmarshal(payload, &event); err != nil || event.Type != "exited" || event.ExitCode == nil || *event.ExitCode != 7 {
			t.Fatalf("unexpected terminal frame %s: %v", payload, err)
		}
		break
	}
	for _, marker := range []string{"READY", "VALUE=from-pty TOKEN=unset", "34 112"} {
		if !strings.Contains(output.String(), marker) {
			t.Errorf("PTY output lacked %q: %q", marker, output.String())
		}
	}
	if target.views.Load() != 0 {
		t.Fatal("viewer was not released")
	}
}
