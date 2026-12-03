package restapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/coder/websocket"
	"github.com/suxuan/suxuan/src/backend/studio/application"
)

const terminalSocketRoute = "GET /api/studio/v1/terminals/{terminal_id}/ws"

type TerminalSessions interface {
	Open(context.Context, string, application.TerminalSize) (application.TerminalOpened, error)
	CloseAgent(context.Context, string) error
	CloseViewer(context.Context, string) error
	Claim(string, string) (*application.TerminalSession, error)
}

func (server *Server) registerTerminalRoutes(mux *http.ServeMux) {
	if server.runtime.Terminals == nil {
		return
	}
	mux.HandleFunc("POST /api/studio/v1/room-agents/{agent_id}/terminal", server.openTerminal)
	mux.HandleFunc("DELETE /api/studio/v1/room-agents/{agent_id}/terminal", server.closeTerminal)
	mux.HandleFunc("DELETE /api/studio/v1/terminals/{terminal_id}", func(w http.ResponseWriter, r *http.Request) {
		if err := server.runtime.Terminals.CloseViewer(r.Context(), r.PathValue("terminal_id")); err != nil {
			server.runtimeError(w, err)
			return
		}
		server.writeJSON(w, http.StatusOK, 0, "OK", nil)
	})
	mux.HandleFunc(terminalSocketRoute, server.terminalSocket)
}

func (server *Server) openTerminal(writer http.ResponseWriter, request *http.Request) {
	size := application.TerminalSize{Cols: 100, Rows: 30}
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&size); err != nil && !errors.Is(err, io.EOF) {
		server.writeJSON(writer, http.StatusBadRequest, 10001, "invalid terminal dimensions", nil)
		return
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		server.writeJSON(writer, http.StatusBadRequest, 10001, "invalid terminal request body", nil)
		return
	}
	opened, err := server.runtime.Terminals.Open(request.Context(), request.PathValue("agent_id"), size)
	if err != nil {
		server.runtimeError(writer, err)
		return
	}
	server.writeJSON(writer, http.StatusCreated, 0, "OK", opened)
}

func (server *Server) closeTerminal(writer http.ResponseWriter, request *http.Request) {
	if err := server.runtime.Terminals.CloseAgent(request.Context(), request.PathValue("agent_id")); err != nil {
		server.runtimeError(writer, err)
		return
	}
	server.writeJSON(writer, http.StatusOK, 0, "OK", nil)
}

func (server *Server) terminalSocket(writer http.ResponseWriter, request *http.Request) {
	host, _, _ := net.SplitHostPort(request.RemoteAddr)
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() || request.Header.Get("Origin") != server.config.AllowedOrigin {
		server.writeJSON(writer, http.StatusForbidden, 10003, "terminal origin is not allowed", nil)
		return
	}
	if !websocketRequest(request) {
		server.writeJSON(writer, http.StatusBadRequest, 10001, "terminal requires WebSocket upgrade", nil)
		return
	}
	tickets := request.URL.Query()["ticket"]
	if len(tickets) != 1 {
		server.writeJSON(writer, http.StatusUnauthorized, 10002, application.ErrTerminalTicket.Error(), nil)
		return
	}
	session, err := server.runtime.Terminals.Claim(request.PathValue("terminal_id"), tickets[0])
	if err != nil {
		server.writeJSON(writer, http.StatusUnauthorized, 10002, application.ErrTerminalTicket.Error(), nil)
		return
	}
	conn, err := websocket.Accept(writer, request, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		if closeErr := session.Close(); closeErr != nil {
			server.config.Logger.Error("close terminal after upgrade failure", "error", closeErr)
		}
		return
	}
	server.serveTerminalSocket(request.Context(), conn, session)
}
