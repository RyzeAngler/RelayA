package codexreturn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/coder/websocket"
)

type blockedError struct{ reason string }

func (e *blockedError) Error() string { return e.reason }

// RPCError represents a JSON-RPC error returned by Codex App Server.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return fmt.Sprintf("Codex RPC error %d: %s", e.Code, e.Message) }

type rpcClient struct {
	connection *websocket.Conn
	nextID     uint64
}

func (a *Adapter) connect(ctx context.Context, threadID, profileRef string) (*rpcClient, error) {
	currentRef, err := a.profile(threadID)
	if err != nil {
		return nil, err
	}
	if currentRef != profileRef {
		return nil, &blockedError{reason: "profile_changed"}
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", a.socket)
	}}
	defer transport.CloseIdleConnections()
	connection, response, err := websocket.Dial(ctx, "ws://localhost/rpc", &websocket.DialOptions{
		HTTPClient: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	})
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return nil, fmt.Errorf("connect registered Codex socket: %w", err)
	}
	connection.SetReadLimit(1024 * 1024)
	client := &rpcClient{connection: connection}
	currentRef, err = a.profile(threadID)
	if err != nil || currentRef != profileRef {
		client.close()
		return nil, &blockedError{reason: "profile_changed"}
	}
	var initialized struct {
		UserAgent string `json:"userAgent"`
		CodexHome string `json:"codexHome"`
	}
	err = client.call(ctx, "initialize", map[string]any{
		// 0.154.0 explicitly exempts codex-backend background connections from
		// mutating process-global originator and user-agent suffix metadata.
		"clientInfo":   map[string]string{"name": "codex-backend", "title": "Suxuan return", "version": "1.0.0"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}, &initialized)
	if err != nil {
		client.close()
		return nil, err
	}
	if initialized.CodexHome != a.config.CodexHome {
		client.close()
		return nil, &blockedError{reason: "server_home_mismatch"}
	}
	fields := strings.Fields(initialized.UserAgent)
	// The originator is process-global and can belong to the Desktop client.
	if len(fields) == 0 || !strings.HasSuffix(fields[0], "/"+a.config.ServerVersion) {
		client.close()
		return nil, &blockedError{reason: "server_version_mismatch"}
	}
	if err := client.write(ctx, map[string]string{"method": "initialized"}); err != nil {
		client.close()
		return nil, err
	}
	return client, nil
}

func (c *rpcClient) close() { _ = c.connection.CloseNow() }

func (c *rpcClient) write(ctx context.Context, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.connection.Write(ctx, websocket.MessageText, payload)
}

func (c *rpcClient) call(ctx context.Context, method string, params, result any) error {
	c.nextID++
	requestID := c.nextID
	if err := c.write(ctx, map[string]any{"id": requestID, "method": method, "params": params}); err != nil {
		return err
	}
	for range 128 {
		kind, payload, err := c.connection.Read(ctx)
		if err != nil {
			return err
		}
		if kind != websocket.MessageText {
			return errors.New("Codex RPC response must be text")
		}
		var message struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *RPCError       `json:"error"`
		}
		if err := json.Unmarshal(payload, &message); err != nil {
			return fmt.Errorf("decode Codex RPC envelope: %w", err)
		}
		if message.Method != "" {
			if len(message.ID) > 0 {
				// This notification client never grants approvals or services tools.
				if err := c.write(ctx, map[string]any{"id": message.ID, "error": RPCError{
					Code: -32601, Message: "Suxuan return client does not handle server requests",
				}}); err != nil {
					return err
				}
			}
			continue
		}
		var responseID uint64
		if err := json.Unmarshal(message.ID, &responseID); err != nil || responseID != requestID {
			return errors.New("Codex RPC response id mismatch")
		}
		if message.Error != nil {
			return message.Error
		}
		if len(message.Result) == 0 || string(message.Result) == "null" {
			return errors.New("Codex RPC response is missing a result")
		}
		return json.Unmarshal(message.Result, result)
	}
	return errors.New("Codex RPC notification limit exceeded")
}

func failureReason(err error) string {
	if blocked, ok := errors.AsType[*blockedError](err); ok {
		return blocked.reason
	}
	if remote, ok := errors.AsType[*RPCError](err); ok {
		if remote.Code == -32601 || strings.Contains(remote.Message, "experimental") ||
			strings.Contains(remote.Message, "queue is unavailable") {
			return "queue_capability_unavailable"
		}
		if strings.Contains(remote.Message, "archived") {
			return "thread_archived"
		}
		if strings.Contains(remote.Message, "ephemeral") {
			return "thread_ephemeral"
		}
		if strings.Contains(remote.Message, "thread not found") || strings.Contains(remote.Message, "no rollout found for thread id ") {
			return "thread_not_found"
		}
		if strings.Contains(remote.Message, "direct app-server input") {
			return "thread_direct_input_forbidden"
		}
		return "server_rejected"
	}
	return "server_unreachable_or_protocol_error"
}

func permanentlyBlocked(err error) bool {
	if _, ok := errors.AsType[*blockedError](err); ok {
		return true
	}
	remote, ok := errors.AsType[*RPCError](err)
	if !ok {
		return false
	}
	// An empty 0.154.0 store reports this missing-thread path as internal error.
	// require_thread produces it before the queue service can mutate anything.
	return remote.Code == -32600 || remote.Code == -32601 || (remote.Code == -32603 &&
		strings.HasPrefix(remote.Message, "failed to read thread:") &&
		strings.Contains(remote.Message, "no rollout found for thread id "))
}
