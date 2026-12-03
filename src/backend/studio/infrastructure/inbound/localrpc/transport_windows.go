//go:build windows

package localrpc

import (
	"errors"
	"fmt"
	"net"
	"os/user"

	winio "github.com/Microsoft/go-winio"
)

func listenEndpoint(endpoint string) (net.Listener, error) {
	current, err := user.Current()
	if err != nil {
		return nil, fmt.Errorf("resolve studio IPC owner: %w", err)
	}
	if current.Uid == "" {
		return nil, errors.New("studio IPC owner SID is empty")
	}
	return winio.ListenPipe(endpoint, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + current.Uid + ")"})
}
