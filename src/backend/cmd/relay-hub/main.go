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
	"syscall"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/localrpc"
	"github.com/relaya/relaya/src/backend/infrastructure/inbound/restapi"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/provider"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/pkg/localapi"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
	"github.com/relaya/relaya/src/backend/platform/lan"
)

const buildVersion = "0.1.0"

type config struct {
	dbPath         string
	ipcPath        string
	httpAddress    string
	apiToken       string
	dataDir        string
	fileDir        string
	staticDir      string
	displayName    string
	relayaName     string
	peerAddress    string
	advertiseHost  string
	discoveryGroup string
	discoveryPort  int
}

func main() {
	dbPath := flag.String("db", "relaya.db", "SQLite database path")
	ipcPath := flag.String("ipc", "relaya.sock", "Unix domain socket path")
	httpAddress := flag.String("http", "127.0.0.1:9090", "Desktop REST listen address")
	apiToken := flag.String("api-token", os.Getenv("RELAYA_API_TOKEN"), "Desktop REST bearer token")
	dataDir := flag.String("data-dir", "", "RelayA data directory")
	fileDir := flag.String("file-dir", "", "RelayA file directory")
	staticDir := flag.String("static-dir", "", "packaged Desktop static files directory")
	displayName := flag.String("display-name", "", "local profile display name")
	relayaName := flag.String("name", "RelayA", "local RelayA name")
	peerAddress := flag.String("peer", "0.0.0.0:39192", "LAN peer TCP listen address")
	advertiseHost := flag.String("peer-host", "", "LAN peer advertised host (defaults to the first active IPv4 address)")
	discoveryGroup := flag.String("discovery-group", "239.255.90.65", "LAN discovery IPv4 multicast group")
	discoveryPort := flag.Int("discovery-port", 39191, "LAN discovery UDP port")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	value := config{dbPath: *dbPath, ipcPath: *ipcPath, httpAddress: *httpAddress, apiToken: *apiToken, dataDir: *dataDir, fileDir: *fileDir, staticDir: *staticDir, displayName: *displayName, relayaName: *relayaName, peerAddress: *peerAddress, advertiseHost: *advertiseHost, discoveryGroup: *discoveryGroup, discoveryPort: *discoveryPort}
	if err := runConfigured(value, logger); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("relay-hub stopped", "error", err)
		os.Exit(1)
	}
}

func run(dbPath, ipcPath string, logger *slog.Logger) error {
	return runConfigured(config{dbPath: dbPath, ipcPath: ipcPath, httpAddress: "127.0.0.1:9090", relayaName: "RelayA"}, logger)
}

func runConfigured(cfg config, logger *slog.Logger) error {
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
	if err := os.MkdirAll(filepath.Dir(cfg.ipcPath), 0o700); err != nil {
		return fmt.Errorf("create IPC directory: %w", err)
	}
	if err := os.MkdirAll(cfg.dataDir, 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	if err := os.MkdirAll(cfg.fileDir, 0o700); err != nil {
		return fmt.Errorf("create file directory: %w", err)
	}

	store, err := sqlite.Open(cfg.dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(context.Background()); err != nil {
		return err
	}
	hostname, _ := os.Hostname()
	if cfg.displayName == "" {
		if current, lookupErr := user.Current(); lookupErr == nil {
			cfg.displayName = current.Name
			if cfg.displayName == "" {
				cfg.displayName = current.Username
			}
		}
	}
	host, portText, _ := net.SplitHostPort(cfg.httpAddress)
	port, _ := strconv.Atoi(portText)
	if err := store.EnsureLocalNode(context.Background(), sqlite.BootstrapConfig{
		DisplayName: cfg.displayName, Timezone: time.Local.String(), DeviceName: hostname,
		Hostname: hostname, OS: runtime.GOOS, Arch: runtime.GOARCH, RelayAName: cfg.relayaName,
		ListenAddress: host, Port: port, AppVersion: buildVersion, ProtocolVersion: localapi.Version,
		DataDirectory: cfg.dataDir, FileDirectory: cfg.fileDir,
	}, time.Now().UTC()); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	events := eventbus.New()
	taskService := application.NewTaskService(store, store, application.SystemClock{}, events)
	runner := provider.NewCommandRunner()
	coordinator := application.NewExecutionCoordinator(taskService, store, runner)
	queue := application.NewExecutionQueue(coordinator, store, 64)
	desktopService := application.NewDesktopService(store, taskService, provider.CommandDetector{}, queue, application.SystemClock{}, events)
	localNode, localNodeErr := desktopService.LocalNode(ctx)
	if localNodeErr != nil {
		return localNodeErr
	}
	localPersonID, localDeviceID, localHubID, err := store.GetLocalProfile(ctx)
	if err != nil {
		return err
	}
	lanManager := lan.New(lan.Config{
		KeyStore: store, HubID: localNode.RelayA.HubID, PersonID: localNode.Person.PersonID,
		DeviceID: localNode.Device.DeviceID, DisplayName: localNode.Person.DisplayName, DeviceName: localNode.Device.Name,
		AppVersion: buildVersion, ProtocolVersion: localapi.Version, PeerAddress: cfg.peerAddress,
		AdvertiseHost: cfg.advertiseHost, DiscoveryGroup: cfg.discoveryGroup, DiscoveryPort: cfg.discoveryPort, Events: events, Peers: store,
	})
	if err := lanManager.Start(ctx); err != nil {
		logger.Warn("LAN discovery unavailable", "error", err)
	} else {
		desktopService.SetConnectionManager(lanManager)
		logger.Info("LAN discovery started", "peer", cfg.peerAddress, "group", cfg.discoveryGroup, "port", cfg.discoveryPort)
	}
	if _, err := desktopService.DetectAgents(ctx, nil); err != nil {
		logger.Warn("initial Agent detection failed", "error", err)
	}

	router := localrpc.NewRouter()
	if err := router.Register("system.health", func(context.Context, localapi.Request) (any, *localapi.Error) {
		return map[string]string{"status": "ok", "protocol_version": localapi.Version}, nil
	}); err != nil {
		return err
	}
	artifactService := application.NewArtifactService(store, cfg.fileDir, localPersonID, application.SystemClock{})
	mcpService := application.NewMCPService(store, taskService, application.SystemClock{})
	mcpService.SetArtifactService(artifactService)
	if err := registerMCPMethods(router, mcpService); err != nil {
		return err
	}
	wireDelivery := application.NewWireDeliveryService(store, taskService, lanManager, localHubID, localPersonID, localDeviceID, application.SystemClock{}, logger)
	wireDelivery.SetArtifactTransfer(artifactService)
	localServer := &localrpc.Server{Endpoint: cfg.ipcPath, Handler: router}
	restServer := restapi.New(restapi.Config{Address: cfg.httpAddress, Token: cfg.apiToken, StaticDir: cfg.staticDir, AppVersion: buildVersion, ProtocolVersion: localapi.Version, Logger: logger}, desktopService, store, events)
	if cfg.apiToken == "" {
		logger.Warn("Desktop REST authentication is disabled; keep the server bound to loopback")
	}
	logger.Info("relay-hub started", "db", cfg.dbPath, "ipc", cfg.ipcPath, "http", cfg.httpAddress)
	errorsChannel := make(chan error, 4)
	go func() { errorsChannel <- localServer.Serve(ctx) }()
	go func() { errorsChannel <- restServer.Serve(ctx) }()
	go func() { errorsChannel <- queue.Run(ctx, 2) }()
	go func() { errorsChannel <- wireDelivery.Run(ctx) }()
	err = <-errorsChannel
	cancel()
	if errors.Is(err, context.Canceled) {
		return ctx.Err()
	}
	return err
}
