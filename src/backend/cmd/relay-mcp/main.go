// Command relay-mcp is a stateless MCP stdio server for RelayA Agent clients.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/localrpc"
	"github.com/relaya/relaya/src/backend/mcpserver"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
	"github.com/relaya/relaya/src/backend/platform/runtimepath"
)

const buildVersion = "0.1.0"

type hubClient struct {
	client localrpc.Client
}

func (c hubClient) Call(ctx context.Context, method string, params, result any) error {
	request, err := localapi.NewRequest(uuid.NewString(), method, params)
	if err != nil {
		return fmt.Errorf("create localrpc request: %w", err)
	}
	return c.client.Call(ctx, request, result)
}

func main() {
	ipcDefault, err := defaultIPCPath()
	if err != nil {
		fmt.Fprintln(os.Stderr, "resolve default IPC endpoint:", err)
		os.Exit(1)
	}
	ipcPath := flag.String("ipc", ipcDefault, "relay-hub private local IPC endpoint")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server, err := mcpserver.New(hubClient{client: localrpc.Client{Endpoint: *ipcPath}}, buildVersion)
	if err != nil {
		logger.Error("create relay-mcp server", "error", err)
		os.Exit(1)
	}
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		logger.Error("relay-mcp stopped", "error", err)
		os.Exit(1)
	}
}

func defaultIPCPath() (string, error) {
	if value := os.Getenv("RELAYA_IPC"); value != "" {
		return value, nil
	}
	return runtimepath.IPCPath()
}
