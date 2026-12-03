// Package mcpserver exposes the deliberately narrow Suxuan Agent collaboration
// surface over MCP stdio. It has no persistence, LAN, or provider-process
// responsibilities; those remain behind the Hub local API.
package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
)

// HubClient is the only dependency the MCP protocol layer needs. The concrete
// implementation in suxuan-mcp translates these calls to local JSON-RPC.
type HubClient interface {
	Call(context.Context, string, any, any) error
}

// Server owns the MCP protocol server and delegates every tool call to Hub.
type Server struct {
	hub    HubClient
	server *mcp.Server
}

// New constructs a suxuan-mcp server with the supported Agent collaboration
// tools. A nil HubClient is rejected before any tool is registered.
func New(hub HubClient, version string) (*Server, error) {
	if hub == nil {
		return nil, fmt.Errorf("mcp Hub client is required")
	}
	if version == "" {
		return nil, fmt.Errorf("mcp server version is required")
	}
	server := &Server{
		hub:    hub,
		server: mcp.NewServer(&mcp.Implementation{Name: "suxuan", Version: version}, nil),
	}
	server.registerTools()
	return server, nil
}

// MCPServer returns the underlying SDK server for embedding and tests.
func (s *Server) MCPServer() *mcp.Server { return s.server }

// Run serves MCP over the supplied transport until the context is cancelled.
func (s *Server) Run(ctx context.Context, transport mcp.Transport) error {
	if s == nil || s.server == nil {
		return fmt.Errorf("mcp server is not initialized")
	}
	if transport == nil {
		return fmt.Errorf("mcp transport is required")
	}
	return s.server.Run(ctx, transport)
}

func (s *Server) registerTools() {
	closedWorld := false
	additive := false
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_profile",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
		Description: "Return the local Suxuan Hub identity and connection state.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input struct{}) (*mcp.CallToolResult, application.LocalNodeView, error) {
		return toolCall[struct{}, application.LocalNodeView](callContext(ctx, request), s.hub, "profile.get", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_members",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
		Description: "List people known to Suxuan, with presence and task-receiving status.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPMembersInput) (*mcp.CallToolResult, application.TeamMemberPage, error) {
		return toolCall[application.MCPMembersInput, application.TeamMemberPage](callContext(ctx, request), s.hub, "team.members", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_agents",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
		Description: "List Agent endpoints registered on the local Suxuan Hub.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPAgentsInput) (*mcp.CallToolResult, application.MCPAgentsResult, error) {
		return toolCall[application.MCPAgentsInput, application.MCPAgentsResult](callContext(ctx, request), s.hub, "team.agents", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_delegate",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive},
		Description: "Create a collaboration task for another Suxuan team member.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPDelegateInput) (*mcp.CallToolResult, application.MCPTaskCreated, error) {
		return toolCall[application.MCPDelegateInput, application.MCPTaskCreated](callContext(ctx, request), s.hub, "task.create", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{Name: "team_result_ack", Description: "Confirm that this original chat has received a terminal task result. Use the exact notification_id and terminal_revision returned by team_task or team_task_wait.", Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive, IdempotentHint: true, OpenWorldHint: &closedWorld}}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPResultAckInput) (*mcp.CallToolResult, application.MCPResultAck, error) {
		return toolCall[application.MCPResultAckInput, application.MCPResultAck](callContext(ctx, request), s.hub, "task.result.ack", input)
	})
	mcp.AddTool(s.server, &mcp.Tool{Name: "team_result_fetch", Annotations: &mcp.ToolAnnotations{DestructiveHint: &additive, OpenWorldHint: &closedWorld}, Description: "Export a visible task result artifact into the Hub controlled local cache and return its verified readable path."}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPResultFetchInput) (*mcp.CallToolResult, application.MCPResultFile, error) {
		return toolCall[application.MCPResultFetchInput, application.MCPResultFile](callContext(ctx, request), s.hub, "task.result.fetch", input)
	})
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_tasks",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
		Description: "List sent or received collaboration tasks.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPTasksInput) (*mcp.CallToolResult, application.TaskPage, error) {
		return toolCall[application.MCPTasksInput, application.TaskPage](callContext(ctx, request), s.hub, "task.list", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_task",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
		Description: "Read one collaboration task visible to the local person.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPTaskInput) (*mcp.CallToolResult, application.TaskDetailView, error) {
		return toolCall[application.MCPTaskInput, application.TaskDetailView](callContext(ctx, request), s.hub, "task.get", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_task_wait",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld},
		Description: "Wait for a task to reach a terminal state, with a bounded timeout.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPTaskWaitInput) (*mcp.CallToolResult, application.MCPTaskWaitResult, error) {
		return toolCall[application.MCPTaskWaitInput, application.MCPTaskWaitResult](callContext(ctx, request), s.hub, "task.wait", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_task_cancel",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true},
		Description: "Cancel a task created by the local person.",
	}, func(ctx context.Context, request *mcp.CallToolRequest, input application.MCPTaskInput) (*mcp.CallToolResult, application.TaskDetailView, error) {
		return toolCall[application.MCPTaskInput, application.TaskDetailView](callContext(ctx, request), s.hub, "task.cancel", input)
	})
}

func toolCall[In, Out any](ctx context.Context, hub HubClient, method string, input In) (*mcp.CallToolResult, Out, error) {
	var output Out
	if err := hub.Call(ctx, method, input, &output); err != nil {
		return nil, output, err
	}
	return nil, output, nil
}

func callContext(ctx context.Context, request *mcp.CallToolRequest) context.Context {
	caller := localapi.Caller{ClientKind: "codex"}
	if request != nil && request.Params != nil {
		if thread, ok := request.Params.Meta["threadId"].(string); ok && len(thread) <= 200 && !strings.ContainsAny(thread, "\x00\r\n") {
			caller.ThreadID = strings.TrimSpace(thread)
		}
		if call, ok := request.Params.Meta["itemId"].(string); ok && len(call) <= 200 {
			caller.CallID = call
		}
	}
	return localapi.WithCaller(ctx, caller)
}
