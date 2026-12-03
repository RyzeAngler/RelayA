// Package mcprpc exposes the MCP-facing local JSON-RPC method bindings on top
// of the Hub's private localrpc router.
package mcprpc

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/infrastructure/inbound/localrpc"
	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
)

// Service is the narrow application facade exposed to suxuan-mcp over local IPC.
type Service interface {
	Profile(context.Context) (application.LocalNodeView, error)
	Members(context.Context, application.MCPMembersInput) (application.TeamMemberPage, error)
	Agents(context.Context, application.MCPAgentsInput) (application.MCPAgentsResult, error)
	Delegate(context.Context, application.MCPDelegateInput) (application.MCPTaskCreated, error)
	Tasks(context.Context, application.MCPTasksInput) (application.TaskPage, error)
	Task(context.Context, application.MCPTaskInput) (application.TaskDetailView, error)
	Wait(context.Context, application.MCPTaskWaitInput) (application.MCPTaskWaitResult, error)
	Cancel(context.Context, application.MCPTaskInput) (application.TaskDetailView, error)
	ResultAck(context.Context, application.MCPResultAckInput) (application.MCPResultAck, error)
	ResultFetch(context.Context, application.MCPResultFetchInput) (application.MCPResultFile, error)
}

// Register binds the Agent collaboration RPC methods onto router. MCP never
// receives direct access to persistence, LAN, or provider runners.
func Register(router *localrpc.Router, service Service) error {
	if router == nil || service == nil {
		return errors.New("MCP local API router and service are required")
	}
	registrations := []struct {
		method  string
		handler localrpc.MethodHandler
	}{
		{"profile.get", rpcHandler[struct{}, application.LocalNodeView](func(ctx context.Context, _ struct{}) (application.LocalNodeView, error) {
			return service.Profile(ctx)
		})},
		{"team.members", rpcHandler[application.MCPMembersInput, application.TeamMemberPage](service.Members)},
		{"team.agents", rpcHandler[application.MCPAgentsInput, application.MCPAgentsResult](service.Agents)},
		{"task.create", rpcHandler[application.MCPDelegateInput, application.MCPTaskCreated](service.Delegate)},
		{"task.list", rpcHandler[application.MCPTasksInput, application.TaskPage](service.Tasks)},
		{"task.result.ack", rpcHandler[application.MCPResultAckInput, application.MCPResultAck](service.ResultAck)},
		{"task.result.fetch", rpcHandler[application.MCPResultFetchInput, application.MCPResultFile](service.ResultFetch)},
		{"task.get", rpcHandler[application.MCPTaskInput, application.TaskDetailView](service.Task)},
		{"task.wait", rpcHandler[application.MCPTaskWaitInput, application.MCPTaskWaitResult](service.Wait)},
		{"task.cancel", rpcHandler[application.MCPTaskInput, application.TaskDetailView](service.Cancel)},
	}
	for _, registration := range registrations {
		if err := router.Register(registration.method, registration.handler); err != nil {
			return err
		}
	}
	return nil
}

func rpcHandler[In any, Out any](call func(context.Context, In) (Out, error)) localrpc.MethodHandler {
	return func(ctx context.Context, request localapi.Request) (any, *localapi.Error) {
		if request.ProtocolVersion != localapi.Version {
			return nil, &localapi.Error{Code: "INCOMPATIBLE_LOCAL_API", Message: "Suxuan bridge and Hub local API versions must match"}
		}
		ctx = localapi.WithCaller(ctx, request.Caller)
		input, err := decodeParams[In](request.Params)
		if err != nil {
			return nil, &localapi.Error{Code: "INVALID_PARAMS", Message: err.Error()}
		}
		output, err := call(ctx, input)
		if err != nil {
			return nil, mapLocalError(err)
		}
		return output, nil
	}
}

func decodeParams[T any](params json.RawMessage) (T, error) {
	var input T
	if len(params) == 0 || string(params) == "null" {
		return input, nil
	}
	if err := json.Unmarshal(params, &input); err != nil {
		return input, err
	}
	return input, nil
}

func mapLocalError(err error) *localapi.Error {
	code := "INTERNAL_ERROR"
	switch {
	case errors.Is(err, application.ErrInvalidArgument):
		code = "INVALID_PARAMS"
	case errors.Is(err, application.ErrNotFound), errors.Is(err, application.ErrTargetNotFound):
		code = "NOT_FOUND"
	case errors.Is(err, application.ErrForbidden), errors.Is(err, application.ErrTaskNotRecipient):
		code = "FORBIDDEN"
	case errors.Is(err, application.ErrRevisionConflict):
		code = "REVISION_CONFLICT"
	}
	return &localapi.Error{Code: code, Message: err.Error()}
}
