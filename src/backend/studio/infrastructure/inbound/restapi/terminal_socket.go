package restapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/suxuan/suxuan/src/backend/studio/application"
)

type terminalControl struct {
	Type string `json:"type"`
	application.TerminalSize
}

type terminalEvent struct {
	Type     string `json:"type"`
	Message  string `json:"message,omitempty"`
	ExitCode *int   `json:"exit_code,omitempty"`
}

func websocketRequest(request *http.Request) bool {
	return strings.EqualFold(request.Header.Get("Upgrade"), "websocket") && request.Header.Get("Sec-WebSocket-Key") != "" && request.Header.Get("Sec-WebSocket-Version") == "13"
}

func (server *Server) serveTerminalSocket(ctx context.Context, conn *websocket.Conn, session *application.TerminalSession) {
	defer func() {
		transportErr := conn.CloseNow()
		if err := session.Close(); err != nil {
			server.config.Logger.Error("close disconnected terminal", "error", err)
		}
		if transportErr != nil && !errors.Is(transportErr, net.ErrClosed) {
			server.config.Logger.Debug("close terminal socket", "error", transportErr)
		}
	}()
	conn.SetReadLimit(16 << 10)
	readDone := make(chan error, 1)
	go func() { readDone <- readTerminalSocket(ctx, conn, session) }()
	for {
		select {
		case <-ctx.Done():
			return
		case err := <-readDone:
			if err != nil && !errors.Is(err, context.Canceled) && websocket.CloseStatus(err) == -1 {
				server.sendTerminalControl(ctx, conn, terminalEvent{Type: "error", Message: err.Error()})
			}
			return
		case chunk, ok := <-session.Output():
			if !ok {
				exit := session.Exit(ctx)
				if exit.Error != nil {
					server.sendTerminalControl(ctx, conn, terminalEvent{Type: "error", Message: exit.Error.Error()})
				}
				server.sendTerminalControl(ctx, conn, terminalEvent{Type: "exited", ExitCode: &exit.Code})
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Write(writeCtx, websocket.MessageBinary, chunk)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (server *Server) sendTerminalControl(ctx context.Context, conn *websocket.Conn, value terminalEvent) {
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := wsjson.Write(writeCtx, conn, value); err != nil {
		server.config.Logger.Debug("send terminal control", "error", err)
	}
}

func readTerminalSocket(ctx context.Context, conn *websocket.Conn, session *application.TerminalSession) error {
	for {
		kind, payload, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if kind == websocket.MessageBinary {
			written, err := session.Write(payload)
			if err != nil {
				return err
			}
			if written != len(payload) {
				return io.ErrShortWrite
			}
			continue
		}
		var control terminalControl
		if err := json.Unmarshal(payload, &control); err != nil || control.Type != "resize" || !control.Valid() {
			return errors.New("invalid terminal resize message")
		}
		if err := session.Resize(control.TerminalSize); err != nil {
			return err
		}
	}
}
