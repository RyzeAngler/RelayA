package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/localrpc"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
)

// registerMCPMethods exposes only the application facade intended for Agent
// collaboration. MCP never receives a repository, LAN manager, or provider
// runner reference.
func registerMCPMethods(router *localrpc.Router, service *application.MCPService) error {
	if router == nil || service == nil {
		return errors.New("MCP local API router and service are required")
	}
	registrations := []struct {
		method  string
		handler localrpc.MethodHandler
	}{
		{"profile.get", mcpRPCHandler[struct{}, application.LocalNodeView](func(ctx context.Context, _ struct{}) (application.LocalNodeView, error) {
			return service.Profile(ctx)
		})},
		{"team.members", mcpRPCHandler[application.MCPMembersInput, application.TeamMemberPage](service.Members)},
		{"team.agents", mcpRPCHandler[application.MCPAgentsInput, application.MCPAgentsResult](service.Agents)},
		{"task.create", mcpRPCHandler[application.MCPDelegateInput, application.MCPTaskCreated](service.Delegate)},
		{"task.list", mcpRPCHandler[application.MCPTasksInput, application.TaskPage](service.Tasks)},
		{"task.result.ack", mcpRPCHandler[application.MCPResultAckInput, application.MCPResultAck](service.ResultAck)},
		{"task.result.fetch", mcpRPCHandler[application.MCPResultFetchInput, application.MCPResultFile](service.ResultFetch)},
		{"task.get", mcpRPCHandler[application.MCPTaskInput, application.TaskDetailView](service.Task)},
		{"task.wait", mcpRPCHandler[application.MCPTaskWaitInput, application.MCPTaskWaitResult](service.Wait)},
		{"task.cancel", mcpRPCHandler[application.MCPTaskInput, application.TaskDetailView](service.Cancel)},
	}
	for _, registration := range registrations {
		if err := router.Register(registration.method, registration.handler); err != nil {
			return err
		}
	}
	return nil
}

func mcpRPCHandler[In any, Out any](call func(context.Context, In) (Out, error)) localrpc.MethodHandler {
	return func(ctx context.Context, request localapi.Request) (any, *localapi.Error) {
		if request.ProtocolVersion != localapi.Version {
			return nil, &localapi.Error{Code: "INCOMPATIBLE_LOCAL_API", Message: "RelayA bridge and Hub local API versions must match"}
		}
		ctx = localapi.WithCaller(ctx, request.Caller)
		input, err := decodeMCPParams[In](request.Params)
		if err != nil {
			return nil, &localapi.Error{Code: "INVALID_PARAMS", Message: err.Error()}
		}
		output, err := call(ctx, input)
		if err != nil {
			return nil, mcpLocalError(err)
		}
		return output, nil
	}
}

func decodeMCPParams[T any](params json.RawMessage) (T, error) {
	var input T
	if len(params) == 0 || string(params) == "null" {
		return input, nil
	}
	if err := json.Unmarshal(params, &input); err != nil {
		return input, err
	}
	return input, nil
}

func mcpLocalError(err error) *localapi.Error {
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
