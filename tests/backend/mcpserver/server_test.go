package mcpserver_test

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/suxuan/suxuan/src/backend/mcpserver"
)

type recordingHub struct {
	mu      sync.Mutex
	methods []string
}

func (h *recordingHub) Call(_ context.Context, method string, _ any, result any) error {
	h.mu.Lock()
	h.methods = append(h.methods, method)
	h.mu.Unlock()
	return json.Unmarshal([]byte(`{"person":{"person_id":"person-local"},"device":{"device_id":"device-local"},"suxuan":{"hub_id":"hub-local"}}`), result)
}

func (h *recordingHub) called(method string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, value := range h.methods {
		if value == method {
			return true
		}
	}
	return false
}

func TestServerExposesOnlyCollaborationTools(t *testing.T) {
	hub := &recordingHub{}
	server, err := mcpserver.New(hub, "test")
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverErr := make(chan error, 1)
	go func() { serverErr <- server.Run(ctx, serverTransport) }()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	got := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		got = append(got, tool.Name)
		if tool.Annotations == nil {
			t.Fatalf("%s has no annotations", tool.Name)
		}
		switch tool.Name {
		case "team_delegate", "team_task_cancel", "team_result_fetch", "team_result_ack":
			if tool.Annotations.ReadOnlyHint {
				t.Fatalf("%s incorrectly read only", tool.Name)
			}
		default:
			if !tool.Annotations.ReadOnlyHint {
				t.Fatalf("%s should be read only", tool.Name)
			}
		}
	}
	sort.Strings(got)
	want := []string{"team_agents", "team_delegate", "team_members", "team_profile", "team_result_ack", "team_result_fetch", "team_task", "team_task_cancel", "team_task_wait", "team_tasks"}
	if len(got) != len(want) {
		t.Fatalf("tool count = %d, want %d (%v)", len(got), len(want), got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("tools = %v, want %v", got, want)
		}
	}

	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "team_profile", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool() returned MCP error: %v", result.Content)
	}
	if result.StructuredContent == nil {
		t.Fatal("CallTool() did not return structured content")
	}
	if !hub.called("profile.get") {
		t.Fatalf("Hub methods = %v, want profile.get", hub.methods)
	}

	cancel()
	select {
	case <-serverErr:
	case <-time.After(time.Second):
		t.Fatal("server did not stop after context cancellation")
	}
}

func TestNewRejectsNilHub(t *testing.T) {
	if _, err := mcpserver.New(nil, "test"); err == nil {
		t.Fatalf("New(nil) error = %v, want an error", err)
	}
}

func TestNewRejectsEmptyVersion(t *testing.T) {
	if _, err := mcpserver.New(&recordingHub{}, ""); err == nil {
		t.Fatalf("New empty version error = %v, want an error", err)
	}
}
