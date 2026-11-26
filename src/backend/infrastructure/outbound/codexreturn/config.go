// Package codexreturn submits fixed RelayA notifications to an explicitly
// registered original Codex App Server. It never starts an App Server.
package codexreturn

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Config is a trusted local registration, never a tool argument. ThreadIDs must
// be registered only after verifying this endpoint owns those original chats.
// Shared CODEX_HOME or thread/read success alone cannot establish ownership.
type Config struct {
	ProfileRef    string   `json:"profile_ref"`
	Endpoint      string   `json:"endpoint"`
	CodexHome     string   `json:"codex_home"`
	ServerVersion string   `json:"server_version"`
	ThreadIDs     []string `json:"thread_ids"`
}

// NotificationFormatter renders the notification body queued to the Codex thread.
type NotificationFormatter func(Request) string

// Option configures an Adapter instance.
type Option func(*Adapter)

// WithTimeout overrides the per-RPC timeout used when talking to Codex.
func WithTimeout(timeout time.Duration) Option {
	return func(a *Adapter) {
		if timeout > 0 {
			a.timeout = timeout
		}
	}
}

// WithNotificationFormatter customizes the notification text submitted to Codex.
func WithNotificationFormatter(formatter NotificationFormatter) Option {
	return func(a *Adapter) {
		if formatter != nil {
			a.formatNotification = formatter
		}
	}
}

type Adapter struct {
	config             Config
	socket             string
	timeout            time.Duration
	formatNotification NotificationFormatter
}

// Config returns a defensive copy of the adapter's validated configuration.
func (a *Adapter) Config() Config {
	if a == nil {
		return Config{}
	}
	copyCfg := a.config
	copyCfg.ThreadIDs = slices.Clone(a.config.ThreadIDs)
	return copyCfg
}

// SocketPath returns the validated Unix socket path for the registered Codex endpoint.
func (a *Adapter) SocketPath() string {
	if a == nil {
		return ""
	}
	return a.socket
}

// NewFromConfigFile reads a same-user registration. An empty path disables
// automatic return. There is deliberately no implicit daemon discovery.
func NewFromConfigFile(path string, opts ...Option) (*Adapter, error) {
	if path == "" {
		adapter := &Adapter{timeout: 5 * time.Second, formatNotification: DefaultNotificationText}
		for _, opt := range opts {
			if opt != nil {
				opt(adapter)
			}
		}
		return adapter, nil
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("Codex return config path must be absolute")
	}
	if _, err := trustedFile(path, false); err != nil {
		return nil, fmt.Errorf("Codex return config: %w", err)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > 64*1024 {
		return nil, errors.New("Codex return config exceeds 64 KiB")
	}
	decoder := json.NewDecoder(io.LimitReader(file, 64*1024+1))
	decoder.DisallowUnknownFields()
	var config Config
	if err := decoder.Decode(&config); err != nil {
		return nil, fmt.Errorf("decode Codex return config: %w", err)
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("Codex return config must contain one JSON object")
	}
	return New(config, opts...)
}

// New validates config and constructs a Codex return Adapter.
func New(config Config, opts ...Option) (*Adapter, error) {
	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || endpoint.Scheme != "unix" || endpoint.Host != "" ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.User != nil ||
		!filepath.IsAbs(endpoint.Path) || filepath.Clean(endpoint.Path) != endpoint.Path {
		return nil, errors.New("Codex return endpoint must be unix:///absolute/socket/path")
	}
	if !validToken(config.ProfileRef) || !filepath.IsAbs(config.CodexHome) ||
		filepath.Clean(config.CodexHome) != config.CodexHome {
		return nil, errors.New("Codex return profile_ref and absolute codex_home are required")
	}
	// This experimental wire contract has been checked against this exact tag.
	if config.ServerVersion != "0.154.0" {
		return nil, errors.New("Codex return supports server_version 0.154.0")
	}
	if len(config.ThreadIDs) == 0 || len(config.ThreadIDs) > 1024 {
		return nil, errors.New("Codex return requires 1..1024 explicitly owned thread_ids")
	}
	config.ThreadIDs = slices.Clone(config.ThreadIDs)
	slices.Sort(config.ThreadIDs)
	for index, id := range config.ThreadIDs {
		if !validThreadID(id) || (index > 0 && config.ThreadIDs[index-1] == id) {
			return nil, errors.New("Codex return thread_ids must be unique canonical UUIDs")
		}
	}
	adapter := &Adapter{
		config:             config,
		socket:             endpoint.Path,
		timeout:            5 * time.Second,
		formatNotification: DefaultNotificationText,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(adapter)
		}
	}
	return adapter, nil
}

func (a *Adapter) profile(threadID string) (string, error) {
	if a == nil || a.socket == "" {
		return "", &blockedError{reason: "endpoint_not_configured"}
	}
	if !validThreadID(threadID) || !slices.Contains(a.config.ThreadIDs, threadID) {
		return "", &blockedError{reason: "thread_owner_not_registered"}
	}
	identity, err := trustedFile(a.socket, true)
	if err != nil {
		return "", err
	}
	// Registrations for unrelated chats can grow without invalidating this one.
	boundConfig := a.config
	boundConfig.ThreadIDs = []string{threadID}
	configJSON, err := json.Marshal(boundConfig)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(append(append(configJSON, '\n'), identity...))
	return a.config.ProfileRef + "@sha256:" + hex.EncodeToString(digest[:]), nil
}

func validThreadID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value && id != uuid.Nil
}

func validToken(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	return strings.IndexFunc(value, func(character rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.", character)
	}) < 0
}
