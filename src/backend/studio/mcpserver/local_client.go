package mcpserver

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	"github.com/suxuan/suxuan/src/backend/pkg/localrpc"
)

type LocalClient struct{ Endpoint string }

func (c LocalClient) Call(ctx context.Context, method string, params, result any) error {
	request, err := localapi.NewRequest(uuid.NewString(), method, params)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	return (localrpc.Client{Endpoint: c.Endpoint}).Call(bounded, request, result)
}
