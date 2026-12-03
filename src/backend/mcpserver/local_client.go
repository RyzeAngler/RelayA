package mcpserver

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	"github.com/suxuan/suxuan/src/backend/pkg/localrpc"
)

// LocalClient forwards call-scoped host metadata over the private Hub endpoint.
type LocalClient struct{ Endpoint string }

func (c LocalClient) Call(ctx context.Context, method string, params, result any) error {
	client := localrpc.Client{Endpoint: c.Endpoint}
	request, err := localapi.NewRequest(uuid.NewString(), method, params)
	if err != nil {
		return err
	}
	healthRequest, err := localapi.NewRequest(uuid.NewString(), "system.health", struct{}{})
	if err != nil {
		return err
	}
	var health struct {
		ProtocolVersion string `json:"protocol_version"`
	}
	if err := client.Call(ctx, healthRequest, &health); err != nil {
		return err
	}
	if health.ProtocolVersion != localapi.Version {
		return fmt.Errorf("Suxuan local API mismatch: bridge %s, Hub %s", localapi.Version, health.ProtocolVersion)
	}
	request.Caller = localapi.CallerFromContext(ctx)
	return client.Call(ctx, request, result)
}
