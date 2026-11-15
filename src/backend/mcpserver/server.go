// Package mcpserver exposes the deliberately narrow RelayA Agent collaboration
// surface over MCP stdio. It has no persistence, LAN, or provider-process
// responsibilities; those remain behind the Hub local API.
package mcpserver

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/relaya/relaya/src/backend/application"
)

// HubClient is the only dependency the MCP protocol layer needs. The concrete
// implementation in relay-mcp translates these calls to local JSON-RPC.
type HubClient interface {
	Call(context.Context, string, any, any) error
}

// Server owns the MCP protocol server and delegates every tool call to Hub.
type Server struct {
	hub    HubClient
	server *mcp.Server
}

// New constructs a relay-mcp server with the supported Agent collaboration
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
		server: mcp.NewServer(&mcp.Implementation{Name: "relaya", Version: version}, nil),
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
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_profile",
		Description: "Return the local RelayA Hub identity and connection state.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input struct{}) (*mcp.CallToolResult, application.LocalNodeView, error) {
		return toolCall[struct{}, application.LocalNodeView](ctx, s.hub, "profile.get", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_members",
		Description: "List people known to RelayA, with presence and task-receiving status.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input application.MCPMembersInput) (*mcp.CallToolResult, application.TeamMemberPage, error) {
		return toolCall[application.MCPMembersInput, application.TeamMemberPage](ctx, s.hub, "team.members", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_agents",
		Description: "List Agent endpoints registered on the local RelayA Hub.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input application.MCPAgentsInput) (*mcp.CallToolResult, application.MCPAgentsResult, error) {
		return toolCall[application.MCPAgentsInput, application.MCPAgentsResult](ctx, s.hub, "team.agents", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_delegate",
		Description: "Create a collaboration task for another RelayA team member.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input application.MCPDelegateInput) (*mcp.CallToolResult, application.MCPTaskCreated, error) {
		return toolCall[application.MCPDelegateInput, application.MCPTaskCreated](ctx, s.hub, "task.create", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_tasks",
		Description: "List sent or received collaboration tasks.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input application.MCPTasksInput) (*mcp.CallToolResult, application.TaskPage, error) {
		return toolCall[application.MCPTasksInput, application.TaskPage](ctx, s.hub, "task.list", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_task",
		Description: "Read one collaboration task visible to the local person.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input application.MCPTaskInput) (*mcp.CallToolResult, application.TaskDetailView, error) {
		return toolCall[application.MCPTaskInput, application.TaskDetailView](ctx, s.hub, "task.get", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_task_wait",
		Description: "Wait for a task to reach a terminal state, with a bounded timeout.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input application.MCPTaskWaitInput) (*mcp.CallToolResult, application.MCPTaskWaitResult, error) {
		return toolCall[application.MCPTaskWaitInput, application.MCPTaskWaitResult](ctx, s.hub, "task.wait", input)
	})

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "team_task_cancel",
		Description: "Cancel a task created by the local person.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input application.MCPTaskInput) (*mcp.CallToolResult, application.TaskDetailView, error) {
		return toolCall[application.MCPTaskInput, application.TaskDetailView](ctx, s.hub, "task.cancel", input)
	})
}

func toolCall[In, Out any](ctx context.Context, hub HubClient, method string, input In) (*mcp.CallToolResult, Out, error) {
	var output Out
	if err := hub.Call(ctx, method, input, &output); err != nil {
		return nil, output, err
	}
	return nil, output, nil
}
