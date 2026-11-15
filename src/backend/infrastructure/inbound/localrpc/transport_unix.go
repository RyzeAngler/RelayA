//go:build !windows

package localrpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/relaya/relaya/src/backend/pkg/localapi"
)

type unixEndpointListener struct {
	net.Listener
	device uint64
	inode  uint64
	path   string
}

func listenEndpoint(endpoint string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(endpoint), 0o700); err != nil {
		return nil, fmt.Errorf("create localrpc directory: %w", err)
	}
	if info, err := os.Lstat(endpoint); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("HUB_ENDPOINT_CONFLICT: localrpc endpoint is not a Unix socket")
		}
		if err := verifyEndpointOwner(info); err != nil {
			return nil, fmt.Errorf("HUB_ENDPOINT_CONFLICT: %w", err)
		}
		reachable, probeErr := probeEndpoint(endpoint)
		if reachable {
			if probeErr != nil {
				return nil, fmt.Errorf("HUB_ALREADY_RUNNING: existing localrpc endpoint health probe failed: %w", probeErr)
			}
			return nil, errors.New("HUB_ALREADY_RUNNING: another Hub owns the localrpc endpoint")
		}
		if probeErr != nil {
			return nil, fmt.Errorf("inspect stale localrpc endpoint: %w", probeErr)
		}
		if err := os.Remove(endpoint); err != nil {
			return nil, fmt.Errorf("remove stale localrpc endpoint: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("inspect localrpc endpoint: %w", err)
	}
	listener, err := net.Listen("unix", endpoint)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(endpoint, 0o600); err != nil {
		_ = listener.Close()
		_ = os.Remove(endpoint)
		return nil, fmt.Errorf("restrict localrpc endpoint permissions: %w", err)
	}
	info, err := os.Lstat(endpoint)
	if err != nil {
		_ = listener.Close()
		_ = os.Remove(endpoint)
		return nil, fmt.Errorf("stat localrpc endpoint: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		_ = listener.Close()
		_ = os.Remove(endpoint)
		return nil, errors.New("stat localrpc endpoint: unsupported file metadata")
	}
	return &unixEndpointListener{Listener: listener, device: uint64(stat.Dev), inode: uint64(stat.Ino), path: endpoint}, nil
}

func cleanupEndpoint(listener net.Listener, endpoint string) {
	owned, ok := listener.(*unixEndpointListener)
	if !ok || owned.path != endpoint {
		return
	}
	info, err := os.Lstat(endpoint)
	if err != nil {
		return
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(stat.Dev) != owned.device || uint64(stat.Ino) != owned.inode {
		return
	}
	_ = os.Remove(endpoint)
}

func dialEndpoint(ctx context.Context, endpoint string) (net.Conn, error) {
	var dialer net.Dialer
	return dialer.DialContext(ctx, "unix", endpoint)
}

func verifyEndpointOwner(info os.FileInfo) error {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("localrpc endpoint owner metadata is unavailable")
	}
	if int(stat.Uid) != os.Getuid() {
		return errors.New("localrpc endpoint is owned by another user")
	}
	return nil
}

func probeEndpoint(endpoint string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	connection, err := dialEndpoint(ctx, endpoint)
	if err != nil {
		if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
			return false, nil
		}
		return false, fmt.Errorf("dial existing localrpc endpoint: %w", err)
	}
	defer connection.Close()
	request, err := localapi.NewRequest("localrpc-probe", "system.health", nil)
	if err != nil {
		return true, fmt.Errorf("create health request: %w", err)
	}
	if err := json.NewEncoder(connection).Encode(request); err != nil {
		return true, fmt.Errorf("send health request: %w", err)
	}
	var response localapi.Response
	if err := json.NewDecoder(connection).Decode(&response); err != nil {
		return true, fmt.Errorf("read health response: %w", err)
	}
	if response.JSONRPC != "2.0" || response.ID != request.ID {
		return true, errors.New("health response has an invalid JSON-RPC envelope")
	}
	if response.Error != nil {
		return true, fmt.Errorf("health request returned %s", response.Error.Code)
	}
	var health struct {
		Status string `json:"status"`
	}
	encoded, err := json.Marshal(response.Result)
	if err != nil {
		return true, fmt.Errorf("encode health result: %w", err)
	}
	if err := json.Unmarshal(encoded, &health); err != nil {
		return true, fmt.Errorf("decode health result: %w", err)
	}
	if health.Status != "ok" {
		return true, fmt.Errorf("health status is %q", health.Status)
	}
	return true, nil
}
