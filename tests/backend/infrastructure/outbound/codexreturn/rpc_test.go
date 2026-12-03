//go:build unix

package codexreturn_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/codexreturn"
)

func TestQueueAcknowledgementProtocolFailuresRemainUnknown(t *testing.T) {
	for _, failure := range []string{"mismatched_id", "malformed_json", "missing_result", "wrong_notification", "binary", "oversized", "timeout"} {
		t.Run(failure, func(t *testing.T) {
			server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
				if r.Method != "thread/queue/add" {
					return false
				}
				switch failure {
				case "mismatched_id":
					reply(c, json.RawMessage(`999`), map[string]any{})
				case "malformed_json":
					_ = c.Write(context.Background(), websocket.MessageText, []byte("{"))
				case "missing_result":
					_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"id":3}`))
				case "wrong_notification":
					reply(c, r.ID, map[string]any{"queuedSubmission": codexreturn.QueuedSubmission{ID: "other", ClientUserMessageID: "other"}})
				case "binary":
					_ = c.Write(context.Background(), websocket.MessageBinary, []byte(`{}`))
				case "oversized":
					_ = c.Write(context.Background(), websocket.MessageText, []byte(strings.Repeat(" ", 1024*1024+1)))
				case "timeout": // Hold the socket open until the client deadline closes it.
				}
				return true
			}}
			adapter, _ := newProtocolAdapter(t, server, codexreturn.WithTimeout(100*time.Millisecond))
			request := registeredRequest(t, adapter)
			receipt, _ := adapter.Enqueue(t.Context(), request)
			if receipt.State != codexreturn.StateDeliveryUnknown {
				t.Fatalf("Enqueue malformed acknowledgement = %+v", receipt)
			}
		})
	}
}

func TestQueueLookupProtocolFailuresCannotProveNotSent(t *testing.T) {
	for _, failure := range []string{"missing_data", "repeated_cursor", "rpc_error", "disconnect"} {
		t.Run(failure, func(t *testing.T) {
			server := new(protocolServer)
			adapter, _ := newProtocolAdapter(t, server)
			request := registeredRequest(t, adapter)
			server.handle = func(c *websocket.Conn, r wireRequest) bool {
				if r.Method != "thread/queue/list" {
					return false
				}
				switch failure {
				case "missing_data":
					reply(c, r.ID, map[string]any{})
				case "repeated_cursor":
					reply(c, r.ID, map[string]any{"data": []any{}, "nextCursor": "same"})
				case "rpc_error":
					reject(c, r.ID, -32600, "session archived")
				case "disconnect":
					_ = c.CloseNow()
				}
				return true
			}
			receipt, _ := adapter.Lookup(t.Context(), request)
			if receipt.State != codexreturn.StateDeliveryUnknown {
				t.Fatalf("Lookup failed = %+v", receipt)
			}
			methods, _ := server.snapshot()
			if strings.Contains(strings.Join(methods, ","), "queue/add") {
				t.Fatalf("Lookup sent: %v", methods)
			}
		})
	}
}

func TestExistingQueueEntryReconcilesWithoutSecondAdd(t *testing.T) {
	server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
		if r.Method != "thread/queue/list" {
			return false
		}
		request := codexreturn.Request{TaskID: "task-1", Revision: 2, NotificationID: "notification-1"}
		reply(c, r.ID, map[string]any{"data": []codexreturn.QueuedSubmission{{ID: "existing", ClientUserMessageID: "notification-1", Input: []codexreturn.TextInput{{Type: "text", Text: codexreturn.DefaultNotificationText(request), TextElements: []any{}}}}}})
		return true
	}}
	adapter, _ := newProtocolAdapter(t, server)
	receipt, err := adapter.Enqueue(t.Context(), registeredRequest(t, adapter))
	methods, _ := server.snapshot()
	if err != nil || receipt.State != codexreturn.StateQueued || receipt.SubmissionID != "existing" || strings.Contains(strings.Join(methods, ","), "queue/add") {
		t.Fatalf("existing Enqueue = %+v, %v, methods %v", receipt, err, methods)
	}
}

func TestBackgroundClientAcceptsOriginalOriginatorAndRejectsServerRequests(t *testing.T) {
	for _, originator := range []string{"codex_cli_rs", "codex-desktop", "original_client"} {
		t.Run(originator, func(t *testing.T) {
			denied := make(chan bool, 1)
			server := &protocolServer{handle: func(c *websocket.Conn, r wireRequest) bool {
				if r.Method != "initialize" {
					return false
				}
				_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"method":"thread/status/changed","params":{}}`))
				_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"id":"approval-1","method":"item/commandExecution/requestApproval","params":{}}`))
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_, payload, err := c.Read(ctx)
				var response struct {
					ID    string               `json:"id"`
					Error codexreturn.RPCError `json:"error"`
				}
				_ = json.Unmarshal(payload, &response)
				denied <- err == nil && response.ID == "approval-1" && response.Error.Code == -32601
				reply(c, r.ID, map[string]string{"codexHome": "/test/codex-home", "userAgent": originator + "/0.154.0 (Mac OS; arm64) unknown"})
				return true
			}}
			adapter, _ := newProtocolAdapter(t, server)
			capability, err := adapter.Check(t.Context(), testThread)
			if err != nil || !capability.Available {
				t.Fatalf("Check original originator = %+v, %v", capability, err)
			}
			if !<-denied {
				t.Fatal("background return client serviced an approval request")
			}
		})
	}
}
