//go:build unix

package localrpc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

func listenEndpoint(endpoint string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(endpoint), 0o700); err != nil {
		return nil, fmt.Errorf("create studio IPC directory: %w", err)
	}
	if err := inspectEndpoint(endpoint); err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(endpoint, 0o600); err != nil {
		return nil, errors.Join(fmt.Errorf("restrict studio IPC permissions: %w", err), listener.Close())
	}
	return listener, nil
}

func inspectEndpoint(endpoint string) error {
	info, err := os.Lstat(endpoint)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect studio IPC endpoint: %w", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode()&os.ModeSocket == 0 || !ok || int(stat.Uid) != os.Getuid() {
		return errors.New("studio IPC endpoint conflict: endpoint is not an owned Unix socket")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	connection, dialErr := (&net.Dialer{}).DialContext(ctx, "unix", endpoint)
	if dialErr == nil {
		return errors.Join(errors.New("studio IPC endpoint is already in use"), connection.Close())
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) && !errors.Is(dialErr, syscall.ENOENT) {
		return fmt.Errorf("probe studio IPC endpoint: %w", dialErr)
	}
	// Recheck identity before removing a stale socket left by a crashed process.
	current, err := os.Lstat(endpoint)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("recheck studio IPC endpoint: %w", err)
	}
	if !os.SameFile(info, current) {
		return errors.New("studio IPC endpoint changed during stale socket check")
	}
	if err := os.Remove(endpoint); err != nil {
		return fmt.Errorf("remove stale studio IPC socket: %w", err)
	}
	return nil
}
