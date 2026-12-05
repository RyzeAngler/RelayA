// Command suxuan-studio runs the independent local Studio daemon.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"

	"github.com/suxuan/suxuan/src/backend/pkg/filelock"
	"github.com/suxuan/suxuan/src/backend/pkg/httpcors"
	"github.com/suxuan/suxuan/src/backend/pkg/lifecycle"
	clientrpc "github.com/suxuan/suxuan/src/backend/pkg/localrpc"
	"github.com/suxuan/suxuan/src/backend/pkg/serviceauth"
	"github.com/suxuan/suxuan/src/backend/platform/runtimepath"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/localrpc"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/clireleases"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

type config struct {
	userAdapterDir, bundledAdapterDir string
	dbPath                            string
	ipcPath                           string
	httpAddress                       string
	apiToken                          string
	allowedOrigin                     string
}

func main() {
	defaultDir, err := runtimepath.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	cfg := config{}
	flag.StringVar(&cfg.dbPath, "db", runtimepath.EnvOr("SUXUAN_STUDIO_DB", filepath.Join(defaultDir, "studio.db")), "independent Studio SQLite path")
	flag.StringVar(&cfg.ipcPath, "ipc", os.Getenv("SUXUAN_STUDIO_IPC"), "private local IPC endpoint (defaults beside studio.db)")
	flag.StringVar(&cfg.httpAddress, "http", runtimepath.EnvOr("SUXUAN_STUDIO_HTTP", "127.0.0.1:9091"), "Studio REST listen address")
	tokenStdin := flag.Bool("api-token-stdin", false, "read Studio credential from a private stdin line")
	flag.StringVar(&cfg.allowedOrigin, "allowed-origin", os.Getenv("SUXUAN_ALLOWED_ORIGIN"), "single allowed loopback UI origin")
	flag.StringVar(&cfg.userAdapterDir, "user-adapter-dir", "", "trusted user adapter root")
	flag.StringVar(&cfg.bundledAdapterDir, "bundled-adapter-dir", "", "trusted packaged adapter root")
	flag.Parse()
	cfg.apiToken, err = serviceauth.Load(os.Stdin, "SUXUAN_STUDIO_API_TOKEN", *tokenStdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read Studio credential:", err)
		os.Exit(1)
	}
	if cfg.ipcPath == "" {
		cfg.ipcPath = filepath.Join(filepath.Dir(cfg.dbPath), "studio.sock")
		if runtime.GOOS == "windows" {
			cfg.ipcPath, err = clientrpc.ServicePipe(filepath.Dir(cfg.dbPath), "studio")
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("suxuan-studio stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config, logger *slog.Logger) (err error) {
	if err := validateConfig(cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.dbPath), 0o700); err != nil {
		return fmt.Errorf("create studio database directory: %w", err)
	}
	// Recovery changes in-flight executions. Elect the sole owner of this
	// control database before opening it or attempting to recover any work.
	release, err := acquireControlDB(cfg.dbPath)
	if err != nil {
		return fmt.Errorf("open Studio control store: %w", err)
	}
	defer func() { err = errors.Join(err, release()) }()
	db, err := sqlite.OpenPools(ctx, cfg.dbPath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	health, err := application.NewHealthService(db.ReaderDB)
	if err != nil {
		return err
	}
	services, err := buildRuntime(ctx, db.WriterDB, db.ReaderDB, logger, cfg)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, shutdownRuntime(ctx, runtimeShutdownBudget, services.terminals, services.turns, services.supervisor, services.registry))
	}()
	if err := services.supervisor.Recover(ctx); err != nil {
		return err
	}
	if err := services.workspace.Recover(ctx); err != nil {
		return err
	}
	rest, err := restapi.New(restapi.Config{
		Address: cfg.httpAddress, Token: cfg.apiToken,
		AllowedOrigin: cfg.allowedOrigin, Logger: logger,
	}, health, restapi.Runtime{Interactions: &services.turns.Interactions, Memory: services.memory, Releases: clireleases.NewChecker(), Catalog: services.registry, Models: services.registry, Terminals: services.terminals, Services: services.supervisor, Events: services.events, Workspace: services.workspace, Usage: services.usage, Diffs: gitinspect.New(), Runs: services.turns})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ipc, err := localrpc.New(cfg.ipcPath, health, cancel, logger)
	if err != nil {
		return err
	}
	logger.Info("suxuan-studio starting", "http", cfg.httpAddress, "ipc", cfg.ipcPath)
	pollDone := make(chan error, 1)
	go func() { pollDone <- services.poller.Run(ctx) }()
	serveErr := serveBoth(ctx, cancel, rest, ipc)
	return errors.Join(serveErr, lifecycleError(<-pollDone))
}

func acquireControlDB(dbPath string) (func() error, error) {
	resolved, err := filepath.EvalSymlinks(dbPath)
	if err == nil {
		dbPath = resolved
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	dir, err := os.OpenRoot(filepath.Dir(dbPath))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return filelock.Acquire(dir, filepath.Base(dbPath)+".studio-lock", true)
}

func validateConfig(cfg config) error {
	if cfg.dbPath == "" || cfg.ipcPath == "" || cfg.apiToken == "" {
		return errors.New("studio database path, IPC endpoint and API token are required")
	}
	host, portText, err := net.SplitHostPort(cfg.httpAddress)
	port, portErr := strconv.Atoi(portText)
	if err != nil || host != "127.0.0.1" || portErr != nil || port < 1 || port > 65535 {
		return errors.New("studio REST address must be 127.0.0.1 with a valid port")
	}
	if cfg.allowedOrigin != "" {
		if _, err := httpcors.New(cfg.allowedOrigin); err != nil {
			return fmt.Errorf("validate studio browser origin: %w", err)
		}
	}
	return nil
}

func serveBoth(ctx context.Context, cancel context.CancelFunc, rest *restapi.Server, ipc *localrpc.Server) error {
	results := make(chan error, 2)
	go func() { results <- rest.Serve(ctx) }()
	go func() { results <- ipc.Serve(ctx) }()
	first := <-results
	cancel()
	second := <-results
	return errors.Join(lifecycleError(first), lifecycleError(second))
}

func lifecycleError(err error) error {
	return lifecycle.WithoutCancellation(err)
}
