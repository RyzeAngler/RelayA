// Package localrpc provides the private local JSON-RPC client transport shared
// by suxuan-mcp and local Hub probes.
package localrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
)

// Client invokes the local Hub API over the platform's private local endpoint.
type Client struct {
	Endpoint string
}

// Call sends one request and decodes its response into result.
func (c Client) Call(ctx context.Context, request localapi.Request, result any) error {
	connection, err := DialEndpoint(ctx, c.Endpoint)
	if err != nil {
		return fmt.Errorf("dial localrpc: %w", err)
	}
	defer connection.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := connection.SetDeadline(deadline); err != nil {
			return err
		}
	}
	stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stop()
	if err := json.NewEncoder(connection).Encode(request); err != nil {
		return fmt.Errorf("encode localrpc request: %w", err)
	}
	var response struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      string          `json:"id"`
		Result  json.RawMessage `json:"result"`
		Error   *localapi.Error `json:"error"`
	}
	if err := json.NewDecoder(bufio.NewReader(connection)).Decode(&response); err != nil {
		return fmt.Errorf("decode localrpc response: %w", err)
	}
	if response.JSONRPC != "2.0" || response.ID == "" || response.ID != request.ID {
		return fmt.Errorf("localrpc response protocol or request identity mismatch")
	}
	if response.Error != nil {
		return fmt.Errorf("localrpc %s: %s", response.Error.Code, response.Error.Message)
	}
	if result == nil {
		return nil
	}
	return json.Unmarshal(response.Result, result)
}
