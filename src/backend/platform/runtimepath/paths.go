// Package runtimepath defines the per-user paths shared by the packaged
// Desktop, Hub, and MCP processes.
package runtimepath

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/suxuan/suxuan/src/backend/pkg/localrpc"
)

// ApplicationName is the stable product name used by Electron and Go when
// resolving the installed application's user data directory.
const ApplicationName = "Suxuan"

// UserDataDir returns the platform-specific per-user application directory.
// It intentionally does not use the installation directory, which may be
// read-only or replaced during an upgrade.
func UserDataDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(base, ApplicationName), nil
}

// DataDir returns the directory containing the product's durable runtime data.
func DataDir() (string, error) {
	root, err := UserDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "data"), nil
}

// IPCPath returns the default Local JSON-RPC endpoint used by packaged builds.
func IPCPath() (string, error) {
	dataDir, err := DataDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		return localrpc.ServicePipe(dataDir, "hub")
	}
	return filepath.Join(dataDir, "hub.sock"), nil
}

func EnvOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
