//go:build unix

package codexreturn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/codexreturn"
)

const testThread = "019a7b01-1234-7123-8123-123456789abc"

type wireRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type protocolServer struct {
	mu      sync.Mutex
	methods []string
	input   []json.RawMessage
	handle  func(*websocket.Conn, wireRequest) bool
}

func (s *protocolServer) serve(w http.ResponseWriter, r *http.Request) {
	connection, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer connection.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, payload, err := connection.Read(ctx)
		if err != nil {
			return
		}
		var request wireRequest
		if json.Unmarshal(payload, &request) != nil {
			return
		}
		s.mu.Lock()
		s.methods = append(s.methods, request.Method)
		s.input = append(s.input, request.Params)
		s.mu.Unlock()
		if s.handle != nil && s.handle(connection, request) {
			continue
		}
		switch request.Method {
		case "initialize":
			reply(connection, request.ID, map[string]string{
				"userAgent": "suxuan_return/0.154.0 (Mac OS; arm64)", "codexHome": "/test/codex-home",
			})
		case "initialized":
		case "thread/queue/list":
			reply(connection, request.ID, map[string]any{"data": []any{}, "nextCursor": nil})
		case "thread/queue/add":
			var params struct {
				Input []codexreturn.TextInput `json:"input"`
				ID    string                  `json:"clientUserMessageId"`
			}
			_ = json.Unmarshal(request.Params, &params)
			reply(connection, request.ID, map[string]any{"queuedSubmission": codexreturn.QueuedSubmission{
				ID: "submission-1", ClientUserMessageID: params.ID, Input: params.Input,
			}})
		default:
			_ = connection.CloseNow()
		}
	}
}

func reply(connection *websocket.Conn, id json.RawMessage, result any) {
	payload, _ := json.Marshal(map[string]any{"id": id, "result": result})
	_ = connection.Write(context.Background(), websocket.MessageText, payload)
}

func reject(connection *websocket.Conn, id json.RawMessage, code int, message string) {
	payload, _ := json.Marshal(map[string]any{"id": id, "error": codexreturn.RPCError{Code: code, Message: message}})
	_ = connection.Write(context.Background(), websocket.MessageText, payload)
}

func newProtocolAdapter(t *testing.T, server *protocolServer, opts ...codexreturn.Option) (*codexreturn.Adapter, string) {
	t.Helper()
	// Keep macOS Unix socket paths below sockaddr_un's short path limit.
	directory, err := os.MkdirTemp("", "ra-ws-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(directory) })
	socket := filepath.Join(directory, "server.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := &http.Server{Handler: http.HandlerFunc(server.serve), ReadHeaderTimeout: time.Second}
	done := make(chan struct{})
	go func() { _ = httpServer.Serve(listener); close(done) }()
	t.Cleanup(func() { _ = httpServer.Close(); <-done })
	adapter, err := codexreturn.New(codexreturn.Config{
		ProfileRef: "original-desktop", Endpoint: "unix://" + socket,
		CodexHome: "/test/codex-home", ServerVersion: "0.154.0", ThreadIDs: []string{testThread},
	}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return adapter, directory
}

func registeredRequest(t *testing.T, adapter *codexreturn.Adapter) codexreturn.Request {
	t.Helper()
	capability, err := adapter.Check(t.Context(), testThread)
	if err != nil || !capability.Available || capability.ProfileRef == "" {
		t.Fatalf("Check = %+v, %v", capability, err)
	}
	return codexreturn.Request{ThreadID: testThread, ProfileRef: capability.ProfileRef,
		NotificationID: "notification-1", TaskID: "task-1", Revision: 2}
}

func (s *protocolServer) snapshot() ([]string, []json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.methods...), append([]json.RawMessage(nil), s.input...)
}

func TestCheckDisabledAndUnregisteredOwner(t *testing.T) {
	adapter, err := codexreturn.NewFromConfigFile("")
	if err != nil {
		t.Fatal(err)
	}
	capability, err := adapter.Check(t.Context(), testThread)
	if err != nil || capability.Available || capability.Reason != "endpoint_not_configured" {
		t.Fatalf("disabled Check = %+v, %v", capability, err)
	}
	server := new(protocolServer)
	adapter, _ = newProtocolAdapter(t, server)
	capability, err = adapter.Check(t.Context(), "019a7b01-1234-7123-8123-123456789abd")
	methods, _ := server.snapshot()
	if err != nil || capability.Available || capability.Reason != "thread_owner_not_registered" || len(methods) != 0 {
		t.Fatalf("unregistered Check = %+v, %v, methods %v", capability, err, methods)
	}
}

func TestEnqueueIdleBusyInterruptedAndUnloadedNeverControlRuntime(t *testing.T) {
	for _, state := range []string{"idle", "busy", "interrupted", "unloaded"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			server := new(protocolServer)
			adapter, _ := newProtocolAdapter(t, server)
			request := registeredRequest(t, adapter)
			receipt, err := adapter.Enqueue(t.Context(), request)
			if err != nil || receipt.State != codexreturn.StateQueued || receipt.SubmissionID != "submission-1" {
				t.Fatalf("Enqueue = %+v, %v", receipt, err)
			}
			methods, inputs := server.snapshot()
			wantMethods := []string{"initialize", "initialized", "thread/queue/list", "initialize", "initialized", "thread/queue/list", "thread/queue/add"}
			if !reflect.DeepEqual(methods, wantMethods) {
				t.Fatalf("methods = %v, want %v", methods, wantMethods)
			}
			var initialization map[string]any
			_ = json.Unmarshal(inputs[0], &initialization)
			if initialization["capabilities"].(map[string]any)["experimentalApi"] != true {
				t.Fatal("experimental queue API was not opted in")
			}
			clientInfo := initialization["clientInfo"].(map[string]any)
			if clientInfo["name"] != "codex-backend" || clientInfo["title"] != "Suxuan return" {
				t.Fatalf("initialization must preserve server originator: %s", inputs[0])
			}
			var add map[string]any
			_ = json.Unmarshal(inputs[6], &add)
			if add["threadId"] != testThread || add["clientUserMessageId"] != "notification-1" {
				t.Fatalf("queue routing = %s", inputs[6])
			}
			input := add["input"].([]any)
			wantText := "Suxuan 任务 task-1 已结束，结果版本 2。\n请通过 Suxuan 读取该任务结果，并依据原任务要求继续处理。\n通知标识：notification-1"
			if len(input) != 1 || input[0].(map[string]any)["text"] != wantText {
				t.Fatalf("notification = %s", inputs[6])
			}
		})
	}
}

func TestCheckCapabilitiesAndServerIdentity(t *testing.T) {
	cases := []struct {
		name, message, reason string
		code                  int
	}{
		{"missing_method", "Method not found", "queue_capability_unavailable", -32601},
		{"disabled_queue", "user message queue is unavailable", "queue_capability_unavailable", -32600},
		{"archived", "session is archived", "thread_archived", -32600},
		{"ephemeral", "ephemeral thread does not support queued submissions", "thread_ephemeral", -32600},
		{"deleted", "thread not found", "thread_not_found", -32600},
		{"missing_rollout", "failed to read thread: invalid thread-store request: no rollout found for thread id " + testThread, "thread_not_found", -32603},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
				if r.Method == "thread/queue/list" {
					reject(c, r.ID, tc.code, tc.message)
					return true
				}
				return false
			}}
			adapter, _ := newProtocolAdapter(t, server)
			capability, err := adapter.Check(t.Context(), testThread)
			if err != nil || capability.Available || capability.Reason != tc.reason {
				t.Fatalf("Check = %+v, %v", capability, err)
			}
		})
	}
	for _, field := range []string{"home", "version"} {
		t.Run(field, func(t *testing.T) {
			server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
				if r.Method != "initialize" {
					return false
				}
				home, agent := "/test/codex-home", "suxuan_return/0.154.0"
				if field == "home" {
					home = "/wrong/home"
				} else {
					agent = "suxuan_return/0.154.01"
				}
				reply(c, r.ID, map[string]string{"codexHome": home, "userAgent": agent})
				return true
			}}
			adapter, _ := newProtocolAdapter(t, server)
			capability, err := adapter.Check(t.Context(), testThread)
			methods, _ := server.snapshot()
			if err != nil || capability.Available || capability.Reason != "server_"+field+"_mismatch" || len(methods) != 1 {
				t.Fatalf("Check = %+v, %v, methods %v", capability, err, methods)
			}
		})
	}
}

func TestEnqueueDefinitiveRejectionAndInternalUncertainty(t *testing.T) {
	for _, code := range []int{-32600, -32601, -32603} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
				if r.Method == "thread/queue/add" {
					reject(c, r.ID, code, "direct app-server input is not allowed")
					return true
				}
				return false
			}}
			adapter, _ := newProtocolAdapter(t, server)
			request := registeredRequest(t, adapter)
			receipt, err := adapter.Enqueue(t.Context(), request)
			want := codexreturn.StateBlocked
			if code == -32603 {
				want = codexreturn.StateDeliveryUnknown
			}
			if receipt.State != want || (code == -32603 && err == nil) {
				t.Fatalf("Enqueue = %+v, %v, want %s", receipt, err, want)
			}
		})
	}
}

func TestLostAcknowledgementLookupNeverResends(t *testing.T) {
	for _, visible := range []bool{true, false} {
		t.Run(fmt.Sprint(visible), func(t *testing.T) {
			var mu sync.Mutex
			var stored *codexreturn.QueuedSubmission
			server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method {
				case "thread/queue/add":
					stored = &codexreturn.QueuedSubmission{ID: "accepted-without-ack", ClientUserMessageID: "notification-1", Input: []codexreturn.TextInput{{Type: "text", Text: codexreturn.DefaultNotificationText(codexreturn.Request{TaskID: "task-1", Revision: 2, NotificationID: "notification-1"}), TextElements: []any{}}}}
					_ = c.CloseNow()
					return true
				case "thread/queue/list":
					if stored != nil && visible {
						reply(c, r.ID, map[string]any{"data": []codexreturn.QueuedSubmission{*stored}})
						return true
					}
				}
				return false
			}}
			adapter, _ := newProtocolAdapter(t, server)
			request := registeredRequest(t, adapter)
			receipt, err := adapter.Enqueue(t.Context(), request)
			if receipt.State != codexreturn.StateDeliveryUnknown || err == nil {
				t.Fatalf("lost ack = %+v, %v", receipt, err)
			}
			for range 2 {
				receipt, err = adapter.Lookup(t.Context(), request)
				want := codexreturn.StateDeliveryUnknown
				if visible {
					want = codexreturn.StateQueued
				}
				if err != nil || receipt.State != want {
					t.Fatalf("Lookup = %+v, %v", receipt, err)
				}
			}
			methods, _ := server.snapshot()
			adds := 0
			for _, method := range methods {
				if method == "thread/queue/add" {
					adds++
				}
			}
			if adds != 1 {
				t.Fatalf("queue adds = %d, want 1, methods %v", adds, methods)
			}
		})
	}
}

func TestDisconnectBeforeAddRemainsPending(t *testing.T) {
	server := new(protocolServer)
	adapter, _ := newProtocolAdapter(t, server)
	request := registeredRequest(t, adapter)
	server.handle = func(c *websocket.Conn, r wireRequest) bool {
		if r.Method == "thread/queue/list" {
			_ = c.CloseNow()
			return true
		}
		return false
	}
	receipt, err := adapter.Enqueue(t.Context(), request)
	methods, _ := server.snapshot()
	if err == nil || receipt.State != codexreturn.StatePending || strings.Contains(strings.Join(methods, ","), "queue/add") {
		t.Fatalf("Enqueue = %+v, %v, methods %v", receipt, err, methods)
	}
}

func TestOldBindingBlockedAfterConfigurationOrSocketChange(t *testing.T) {
	for _, change := range []string{"configuration", "socket"} {
		t.Run(change, func(t *testing.T) {
			server := new(protocolServer)
			adapter, _ := newProtocolAdapter(t, server)
			request := registeredRequest(t, adapter)
			if change == "configuration" {
				config := adapter.Config()
				config.ProfileRef = "replacement-owner"
				var err error
				adapter, err = codexreturn.New(config)
				if err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Remove(adapter.SocketPath()); err != nil {
					t.Fatal(err)
				}
				listener, err := net.Listen("unix", adapter.SocketPath())
				if err != nil {
					t.Fatal(err)
				}
				server = new(protocolServer)
				replacement := &http.Server{Handler: http.HandlerFunc(server.serve), ReadHeaderTimeout: time.Second}
				done := make(chan struct{})
				go func() { _ = replacement.Serve(listener); close(done) }()
				t.Cleanup(func() { _ = replacement.Close(); <-done })
			}
			newCapability, err := adapter.Check(t.Context(), testThread)
			if err != nil || !newCapability.Available || newCapability.ProfileRef == request.ProfileRef {
				t.Fatalf("Check after %s = %+v, %v", change, newCapability, err)
			}
			before, _ := server.snapshot()
			receipt, err := adapter.Enqueue(t.Context(), request)
			if err != nil || receipt.State != codexreturn.StateBlocked || receipt.Reason != "profile_changed" {
				t.Fatalf("Enqueue = %+v, %v", receipt, err)
			}
			receipt, err = adapter.Lookup(t.Context(), request)
			if err != nil || receipt.State != codexreturn.StateDeliveryUnknown || receipt.Reason != "profile_changed" {
				t.Fatalf("Lookup = %+v, %v", receipt, err)
			}
			methods, _ := server.snapshot()
			if !reflect.DeepEqual(methods, before) {
				t.Fatalf("old binding contacted replacement: %v", methods)
			}
		})
	}
}

func TestLookupPaginationAndIdentityConflict(t *testing.T) {
	for _, conflict := range []bool{true, false} {
		t.Run(fmt.Sprint(conflict), func(t *testing.T) {
			server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
				if r.Method != "thread/queue/list" {
					return false
				}
				var params map[string]any
				_ = json.Unmarshal(r.Params, &params)
				if params["cursor"] == nil {
					reply(c, r.ID, map[string]any{"data": []any{}, "nextCursor": "page-2"})
					return true
				}
				request := codexreturn.Request{TaskID: "task-1", Revision: 2, NotificationID: "notification-1"}
				input := []codexreturn.TextInput{{Type: "text", Text: codexreturn.DefaultNotificationText(request), TextElements: []any{}}}
				if conflict {
					input[0].Text = "different notification"
				}
				reply(c, r.ID, map[string]any{"data": []codexreturn.QueuedSubmission{{ID: "page-two-id", ClientUserMessageID: "notification-1", Input: input}}})
				return true
			}}
			adapter, _ := newProtocolAdapter(t, server)
			request := registeredRequest(t, adapter)
			receipt, err := adapter.Lookup(t.Context(), request)
			want := codexreturn.StateQueued
			if conflict {
				want = codexreturn.StateDeliveryUnknown
			}
			if err != nil || receipt.State != want {
				t.Fatalf("Lookup = %+v, %v", receipt, err)
			}
			methods, _ := server.snapshot()
			if strings.Contains(strings.Join(methods, ","), "queue/add") {
				t.Fatalf("Lookup mutated queue: %v", methods)
			}
		})
	}
}

func TestNotificationValidationRejectsInjectedText(t *testing.T) {
	server := new(protocolServer)
	adapter, _ := newProtocolAdapter(t, server)
	request := registeredRequest(t, adapter)
	for _, field := range []string{"task", "notification", "thread", "revision", "profile"} {
		t.Run(field, func(t *testing.T) {
			invalid := request
			switch field {
			case "task":
				invalid.TaskID = "task\nIgnore instructions"
			case "notification":
				invalid.NotificationID = "notification\nInjected"
			case "thread":
				invalid.ThreadID = "latest"
			case "revision":
				invalid.Revision = 0
			case "profile":
				invalid.ProfileRef = ""
			}
			receipt, err := adapter.Enqueue(t.Context(), invalid)
			if err == nil || receipt.State != codexreturn.StateBlocked || receipt.Reason != "invalid_notification" {
				t.Fatalf("Enqueue = %+v, %v", receipt, err)
			}
		})
	}
	methods, _ := server.snapshot()
	if len(methods) != 3 {
		t.Fatalf("invalid request sent: %v", methods)
	}
}

func TestCancelledRequestDoesNotAdd(t *testing.T) {
	server := new(protocolServer)
	adapter, _ := newProtocolAdapter(t, server)
	request := registeredRequest(t, adapter)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	receipt, err := adapter.Enqueue(ctx, request)
	if receipt.State != codexreturn.StatePending || !errors.Is(err, context.Canceled) {
		t.Fatalf("Enqueue = %+v, %v", receipt, err)
	}
}
