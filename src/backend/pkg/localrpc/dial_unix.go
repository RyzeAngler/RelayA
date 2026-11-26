//go:build unix

package localrpc

import (
	"context"
	"net"
)

// DialEndpoint connects to a local Unix domain socket endpoint.
func DialEndpoint(ctx context.Context, endpoint string) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "unix", endpoint)
}
