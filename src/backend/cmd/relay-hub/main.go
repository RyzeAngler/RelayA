// Command relay-hub runs the local RelayA Hub daemon.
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
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/localrpc"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/mcprpc"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/restapi"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/codexreturn"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/filestore"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/lanadapter"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/provider"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/pkg/hubprotocol"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
	"github.com/relaya/relaya/src/backend/platform/lan"
	"github.com/relaya/relaya/src/backend/platform/runtimepath"
)

var buildVersion = "0.2.0"

type config struct {
	dbPath            string
	ipcPath           string
	httpAddress       string
	apiToken          string
	allowedOrigin     string
	dataDir           string
	fileDir           string
	staticDir         string
	displayName       string
	relayaName        string
	peerAddress       string
	advertiseHost     string
	discoveryGroup    string
	discoveryPort     int
	codexReturnConfig string
}

type hubRuntime struct {
	localServer    *localrpc.Server
	restServer     *restapi.Server
	queue          *application.ExecutionQueue
	wireDelivery   *application.WireDeliveryService
	returnDelivery *application.ReturnDeliveryService
	lanManager     *lan.Manager
}

func main() {
	dbPath := flag.String("db", "relaya.db", "SQLite database path")
	ipcDefault, ipcErr := runtimepath.IPCPath()
	if ipcErr != nil {
		fmt.Fprintln(os.Stderr, "resolve default IPC endpoint:", ipcErr)
		os.Exit(1)
	}
	ipcPath := flag.String("ipc", ipcDefault, "private local IPC endpoint")
	httpAddress := flag.String("http", "127.0.0.1:9090", "Desktop REST listen address")
	apiToken := flag.String("api-token", os.Getenv("RELAYA_API_TOKEN"), "Desktop REST bearer token")
	allowedOrigin := flag.String("allowed-origin", "", "Desktop REST allowed browser origin")
	dataDir := flag.String("data-dir", "", "RelayA data directory")
	fileDir := flag.String("file-dir", "", "RelayA file directory")
	staticDir := flag.String("static-dir", "", "packaged Desktop static files directory")
	displayName := flag.String("display-name", "", "local profile display name")
	relayaName := flag.String("name", "RelayA", "local RelayA name")
	peerAddress := flag.String("peer", "0.0.0.0:39192", "LAN peer TCP listen address")
	advertiseHost := flag.String("peer-host", "", "LAN peer advertised host (defaults to the first active IPv4 address)")
	discoveryGroup := flag.String("discovery-group", "239.255.90.65", "LAN discovery IPv4 multicast group")
	discoveryPort := flag.Int("discovery-port", 39191, "LAN discovery UDP port")
	codexReturnConfig := flag.String("codex-return-config", os.Getenv("RELAYA_CODEX_RETURN_CONFIG"), "trusted original Codex App Server registration file (automatic result return is disabled when empty)")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	value := config{
		codexReturnConfig: *codexReturnConfig, dbPath: *dbPath, ipcPath: *ipcPath,
		httpAddress: *httpAddress, apiToken: *apiToken, allowedOrigin: *allowedOrigin,
		dataDir: *dataDir, fileDir: *fileDir, staticDir: *staticDir,
		displayName: *displayName, relayaName: *relayaName, peerAddress: *peerAddress,
		advertiseHost: *advertiseHost, discoveryGroup: *discoveryGroup, discoveryPort: *discoveryPort,
	}
	if err := runConfigured(value, logger); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("relay-hub stopped", "error", err)
		os.Exit(1)
	}
}

func runConfigured(cfg config, logger *slog.Logger) error {
	if err := validateConfig(cfg); err != nil {
		return err
	}
	if err := prepareDirectories(&cfg); err != nil {
		return err
	}
	store, err := bootstrapStore(cfg)
	if err != nil {
		return err
	}
	defer store.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	rt, err := wireServices(ctx, cancel, cfg, store, logger)
	if err != nil {
		return err
	}
	logger.Info("relay-hub started", "db", cfg.dbPath, "ipc", cfg.ipcPath, "http", cfg.httpAddress)
	return runLifecycle(ctx, cancel, rt)
}

func prepareDirectories(cfg *config) error {
	if cfg.dataDir == "" {
		cfg.dataDir = filepath.Dir(cfg.dbPath)
	}
	if cfg.fileDir == "" {
		cfg.fileDir = filepath.Join(cfg.dataDir, "files")
	}
	if absolute, err := filepath.Abs(cfg.dataDir); err == nil {
		cfg.dataDir = absolute
	}
	if absolute, err := filepath.Abs(cfg.fileDir); err == nil {
		cfg.fileDir = absolute
	}
	if err := os.MkdirAll(filepath.Dir(cfg.dbPath), 0o700); err != nil {
		return fmt.Errorf("create database directory: %w", err)
	}
	if err := os.MkdirAll(cfg.dataDir, 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	if err := os.MkdirAll(cfg.fileDir, 0o700); err != nil {
		return fmt.Errorf("create file directory: %w", err)
	}
	return nil
}

func bootstrapStore(cfg config) (*sqlite.Store, error) {
	store, err := sqlite.Open(cfg.dbPath)
	if err != nil {
		return nil, err
	}
	if err := store.Migrate(context.Background()); err != nil {
		_ = store.Close()
		return nil, err
	}
	hostname, err := os.Hostname()
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("resolve local hostname: %w", err)
	}
	displayName := cfg.displayName
	if displayName == "" {
		current, lookupErr := user.Current()
		if lookupErr != nil {
			_ = store.Close()
			return nil, fmt.Errorf("resolve local user: %w", lookupErr)
		}
		displayName = current.Name
		if displayName == "" {
			displayName = current.Username
		}
		if displayName == "" {
			_ = store.Close()
			return nil, errors.New("local user has no display name")
		}
	}
	host, portText, err := net.SplitHostPort(cfg.httpAddress)
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("parse REST address: %w", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("parse REST port: %w", err)
	}
	if err := store.EnsureLocalNode(context.Background(), sqlite.BootstrapConfig{
		DisplayName: displayName, Timezone: time.Local.String(), DeviceName: hostname,
		Hostname: hostname, OS: runtime.GOOS, Arch: runtime.GOARCH, RelayAName: cfg.relayaName,
		ListenAddress: host, Port: port, AppVersion: buildVersion, ProtocolVersion: hubprotocol.Version,
		DataDirectory: cfg.dataDir, FileDirectory: cfg.fileDir,
	}, time.Now().UTC()); err != nil {
		_ = store.Close()
		return nil, err
	}
	return store, nil
}

func wireServices(ctx context.Context, cancel context.CancelFunc, cfg config, store *sqlite.Store, logger *slog.Logger) (*hubRuntime, error) {
	files := filestore.New()
	events := eventbus.New()
	clock := application.SystemClock{}

	runner := provider.NewCommandRunner()
	supervisor, err := application.NewExecutionSupervisor(runner)
	if err != nil {
		return nil, err
	}
	taskService, err := application.NewTaskService(store, store, clock, events, supervisor, files)
	if err != nil {
		return nil, err
	}
	localNode, err := store.GetLocalNode(ctx)
	if err != nil {
		return nil, err
	}
	localPersonID, localDeviceID, localHubID, err := store.GetLocalProfile(ctx)
	if err != nil {
		return nil, err
	}
	artifactService, err := application.NewArtifactService(store, files, cfg.fileDir, localPersonID, clock)
	if err != nil {
		return nil, err
	}
	resultCollector, err := application.NewResultCollector(application.ResultCollectorConfig{
		FileDirectory: cfg.fileDir, OwnerPersonID: localPersonID, Files: files, Clock: clock,
	})
	if err != nil {
		return nil, err
	}
	coordinator, err := application.NewExecutionCoordinator(taskService, store, supervisor, resultCollector, files)
	if err != nil {
		return nil, err
	}
	queue, err := application.NewExecutionQueue(coordinator, store, 64, clock, logger)
	if err != nil {
		return nil, err
	}
	lanManager, err := lan.New(lan.Config{
		KeyStore:        store,
		HubID:           localNode.RelayA.HubID,
		AppVersion:      buildVersion,
		ProtocolVersion: hubprotocol.Version,
		PeerAddress:     cfg.peerAddress,
		AdvertiseHost:   cfg.advertiseHost,
		DiscoveryGroup:  cfg.discoveryGroup,
		DiscoveryPort:   cfg.discoveryPort,
		Events:          events,
		Peers:           lanadapter.NewPeerStore(store),
		Snapshot:        store,
	})
	if err != nil {
		return nil, err
	}
	if err := lanManager.Start(ctx); err != nil {
		return nil, fmt.Errorf("start LAN manager: %w", err)
	}
	logger.Info("LAN discovery started", "peer", cfg.peerAddress, "group", cfg.discoveryGroup, "port", cfg.discoveryPort)

	desktopService, err := application.NewDesktopService(
		store, taskService, provider.CommandDetector{Adapter: runner}, queue,
		lanadapter.NewConnectionManager(lanManager), files, files, clock, events,
	)
	if err != nil {
		return nil, err
	}
	if _, err := desktopService.DetectAgents(ctx, nil); err != nil {
		return nil, fmt.Errorf("detect local Agents: %w", err)
	}

	router := localrpc.NewRouter()
	if err := router.Register("system.health", func(context.Context, localapi.Request) (any, *localapi.Error) {
		return map[string]string{"status": "ok", "protocol_version": localapi.Version}, nil
	}); err != nil {
		return nil, err
	}
	if err := router.Register("system.shutdown", func(context.Context, localapi.Request) (any, *localapi.Error) {
		cancel()
		return map[string]string{"status": "shutting_down"}, nil
	}); err != nil {
		return nil, err
	}

	mcpService, err := application.NewMCPService(store, taskService, artifactService, files, store.Repositories().Returns, clock)
	if err != nil {
		return nil, err
	}
	returnAdapter := codexreturn.NewConfiguredReturnAdapter(cfg.codexReturnConfig, logger)
	mcpService.SetReturnAdapter(returnAdapter)
	returnDelivery, err := application.NewReturnDeliveryService(store, returnAdapter, clock, logger)
	if err != nil {
		return nil, err
	}
	if err := mcprpc.Register(router, mcpService); err != nil {
		return nil, err
	}
	wireDelivery, err := application.NewWireDeliveryService(store, taskService, lanManager, artifactService, localHubID, localPersonID, localDeviceID, clock, logger)
	if err != nil {
		return nil, err
	}

	return &hubRuntime{
		localServer:    &localrpc.Server{Endpoint: cfg.ipcPath, Handler: router},
		restServer:     restapi.New(restapi.Config{Address: cfg.httpAddress, Token: cfg.apiToken, StaticDir: cfg.staticDir, AppVersion: buildVersion, ProtocolVersion: localapi.Version, AllowedOrigin: cfg.allowedOrigin, Logger: logger}, desktopService, store, events),
		queue:          queue,
		wireDelivery:   wireDelivery,
		returnDelivery: returnDelivery,
		lanManager:     lanManager,
	}, nil
}

func runLifecycle(ctx context.Context, cancel context.CancelFunc, rt *hubRuntime) error {
	errorsChannel := make(chan error, 6)
	var services sync.WaitGroup
	startService := func(run func() error) {
		services.Add(1)
		go func() {
			defer services.Done()
			errorsChannel <- run()
		}()
	}
	startService(func() error { return rt.localServer.Serve(ctx) })
	startService(func() error { return rt.restServer.Serve(ctx) })
	startService(func() error { return rt.queue.Run(ctx, 2) })
	startService(func() error { return rt.wireDelivery.Run(ctx) })
	startService(func() error { return rt.returnDelivery.Run(ctx) })
	startService(func() error {
		select {
		case err := <-rt.lanManager.Errors():
			return fmt.Errorf("LAN manager failed: %w", err)
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	err := <-errorsChannel
	cancel()
	services.Wait()
	if errors.Is(err, context.Canceled) {
		return ctx.Err()
	}
	return err
}

func validateConfig(cfg config) error {
	if cfg.dbPath == "" {
		return errors.New("SQLite database path is required")
	}
	if cfg.ipcPath == "" {
		return errors.New("local IPC endpoint is required")
	}
	if cfg.httpAddress == "" {
		return errors.New("REST address is required")
	}
	host, portText, err := net.SplitHostPort(cfg.httpAddress)
	if err != nil {
		return fmt.Errorf("parse REST address: %w", err)
	}
	if host != "127.0.0.1" {
		return errors.New("REST address must bind to 127.0.0.1")
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("REST port must be between 1 and 65535")
	}
	if cfg.apiToken == "" {
		return errors.New("Desktop REST API token is required")
	}
	if strings.ContainsAny(cfg.allowedOrigin, "\x00\r\n") {
		return errors.New("allowed browser origin contains a control character")
	}
	return nil
}
