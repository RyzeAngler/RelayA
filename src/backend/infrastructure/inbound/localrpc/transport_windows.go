//go:build windows

package localrpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/user"

	winio "github.com/Microsoft/go-winio"
)

func listenEndpoint(endpoint string) (net.Listener, error) {
	current, err := user.Current()
	if err != nil {
		return nil, fmt.Errorf("resolve current Windows user SID: %w", err)
	}
	if current.Uid == "" {
		return nil, errors.New("resolve current Windows user SID: empty SID")
	}
	securityDescriptor := "D:P(A;;GA;;;" + current.Uid + ")"
	return winio.ListenPipe(endpoint, &winio.PipeConfig{SecurityDescriptor: securityDescriptor})
}

func cleanupEndpoint(net.Listener, string) {}

func dialEndpoint(ctx context.Context, endpoint string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, endpoint)
}
