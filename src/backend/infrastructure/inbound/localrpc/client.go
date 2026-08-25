package localrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"

	"github.com/relaya/relaya/src/backend/pkg/localapi"
)

// Client invokes the local Hub API over a Unix domain socket.
type Client struct {
	Endpoint string
}

// Call sends one request and decodes its response into result.
func (c Client) Call(ctx context.Context, request localapi.Request, result any) error {
	var dialer net.Dialer
	connection, err := dialer.DialContext(ctx, "unix", c.Endpoint)
	if err != nil {
		return fmt.Errorf("dial localrpc: %w", err)
	}
	defer connection.Close()
	if err := json.NewEncoder(connection).Encode(request); err != nil {
		return fmt.Errorf("encode localrpc request: %w", err)
	}
	var response localapi.Response
	if err := json.NewDecoder(bufio.NewReader(connection)).Decode(&response); err != nil {
		return fmt.Errorf("decode localrpc response: %w", err)
	}
	if response.Error != nil {
		return fmt.Errorf("localrpc %s: %s", response.Error.Code, response.Error.Message)
	}
	encoded, err := json.Marshal(response.Result)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, result)
}
