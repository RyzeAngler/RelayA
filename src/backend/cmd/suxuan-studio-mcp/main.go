// Command suxuan-studio-mcp bridges read-only Studio context tools over stdio.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/suxuan/suxuan/src/backend/studio/mcpserver"
)

var buildVersion = "0.2.0"

func main() {
	endpoint := flag.String("ipc", os.Getenv("SUXUAN_STUDIO_IPC"), "absolute suxuan-studio private IPC endpoint")
	flag.Parse()
	if err := validateEndpoint(*endpoint); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	server, err := mcpserver.New(mcpserver.LocalClient{Endpoint: *endpoint}, buildVersion)
	if err == nil {
		err = server.Run(ctx, &mcp.StdioTransport{})
	}
	if err != nil && ctx.Err() == nil {
		fmt.Fprintln(os.Stderr, "suxuan-studio-mcp:", err)
		os.Exit(1)
	}
}
func validateEndpoint(endpoint string) error {
	if endpoint == "" || strings.ContainsAny(endpoint, "\x00\r\n") {
		return errors.New("-ipc requires an absolute private Studio endpoint")
	}
	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(endpoint, `\\.\pipe\`) {
			return errors.New("-ipc must be an absolute Windows named pipe")
		}
		return nil
	}
	if !filepath.IsAbs(endpoint) {
		return errors.New("-ipc must be an absolute Unix socket path")
	}
	return nil
}
