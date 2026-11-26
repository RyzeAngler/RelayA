//go:build windows

package localrpc

import (
	"context"
	"net"

	winio "github.com/Microsoft/go-winio"
)

// DialEndpoint connects to a local Windows named pipe endpoint.
func DialEndpoint(ctx context.Context, endpoint string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, endpoint)
}
