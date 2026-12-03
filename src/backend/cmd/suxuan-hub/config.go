package main

import (
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/pkg/httpcors"
	"net"
	"strconv"
)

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
	suxuanName        string
	peerAddress       string
	advertiseHost     string
	discoveryGroup    string
	discoveryPort     int
	codexReturnConfig string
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
	if cfg.allowedOrigin != "" {
		if err := httpcors.ValidateOrigin(cfg.allowedOrigin); err != nil {
			return fmt.Errorf("allowed browser origin: %w", err)
		}
	}
	return nil
}
