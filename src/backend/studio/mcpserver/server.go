// Package mcpserver exposes only three read-only Studio context tools.
package mcpserver

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type StudioClient interface {
	Call(context.Context, string, any, any) error
}
type Server struct {
	client StudioClient
	server *mcp.Server
}
type ProjectInput struct {
	ProjectID string `json:"project_id"`
}
type MessagesInput struct {
	RoomID   string `json:"room_id"`
	AfterSeq int64  `json:"after_seq,omitempty"`
}
type ConsensusResult struct {
	Items []chatroom.ConsensusItem `json:"items"`
}
type MessagesResult struct {
	Items    []chatroom.RoomMessage `json:"items"`
	AfterSeq int64                  `json:"after_seq"`
}

func New(client StudioClient, version string) (*Server, error) {
	if client == nil || version == "" {
		return nil, errors.New("studio MCP client and version are required")
	}
	server := &Server{client: client, server: mcp.NewServer(&mcp.Implementation{Name: "suxuan-studio", Version: version}, nil)}
	server.registerTools()
	return server, nil
}
func (s *Server) MCPServer() *mcp.Server { return s.server }
func (s *Server) Run(ctx context.Context, transport mcp.Transport) error {
	if transport == nil {
		return errors.New("studio MCP transport is required")
	}
	return s.server.Run(ctx, transport)
}
func (s *Server) registerTools() {
	closedWorld, destructive := false, false
	annotations := &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &destructive, IdempotentHint: true, OpenWorldHint: &closedWorld}
	mcp.AddTool(s.server, &mcp.Tool{Name: "studio_read_consensus", Description: "Read confirmed project consensus from a registered local Studio project.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, input ProjectInput) (*mcp.CallToolResult, ConsensusResult, error) {
		var items []chatroom.ConsensusItem
		err := s.client.Call(ctx, "studio.read_consensus", input, &items)
		return nil, ConsensusResult{Items: items}, err
	})
	mcp.AddTool(s.server, &mcp.Tool{Name: "studio_read_messages", Description: "Read committed room messages whose seq is greater than after_seq. Streaming placeholders are excluded.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, input MessagesInput) (*mcp.CallToolResult, MessagesResult, error) {
		var items []chatroom.RoomMessage
		err := s.client.Call(ctx, "studio.read_messages", input, &items)
		return nil, MessagesResult{Items: items, AfterSeq: input.AfterSeq}, err
	})
	mcp.AddTool(s.server, &mcp.Tool{Name: "studio_read_git_diff", Description: "Read registered-project Git status, staged and unstaged diff. Truncated output is marked explicitly; changes are not attributed to one agent.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, input ProjectInput) (*mcp.CallToolResult, chatroom.GitDiff, error) {
		var result chatroom.GitDiff
		err := s.client.Call(ctx, "studio.read_git_diff", input, &result)
		return nil, result, err
	})
}
