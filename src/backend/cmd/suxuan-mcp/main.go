// Command suxuan-mcp is a stateless MCP stdio server for Suxuan Agent clients.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/suxuan/suxuan/src/backend/mcpserver"
	"github.com/suxuan/suxuan/src/backend/platform/runtimepath"
)

var buildVersion = "0.3.1"

func main() {
	ipcDefault, err := defaultIPCPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "resolve default IPC endpoint:", err)
		os.Exit(1)
	}
	ipcPath := flag.String("ipc", ipcDefault, "suxuan-hub private local IPC endpoint")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server, err := mcpserver.New(mcpserver.LocalClient{Endpoint: *ipcPath}, buildVersion)
	if err != nil {
		logger.Error("create suxuan-mcp server", "error", err)
		os.Exit(1)
	}
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		logger.Error("suxuan-mcp stopped", "error", err)
		os.Exit(1)
	}
}

func defaultIPCPath() (string, error) {
	if value := os.Getenv("SUXUAN_IPC"); value != "" {
		return value, nil
	}
	return runtimepath.IPCPath()
}
