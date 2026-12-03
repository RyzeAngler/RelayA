package lan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
)

// Manager owns discovery, authenticated peer sessions and the in-memory
// presence projection consumed by the desktop API.
type Manager struct {
	config        Config
	mu            sync.RWMutex
	key           string
	keyRevision   uint64
	peers         map[string]*peerEntry
	sessions      map[string]*peerSession
	dialing       map[string]struct{}
	messages      chan wire.Envelope
	errors        chan error
	errorOnce     sync.Once
	listener      net.Listener
	udp           *net.UDPConn
	listenAddr    string
	instanceNonce string
	localIdentity identity.KeyPair
	started       bool
	starting      bool
	closing       bool
	lifetime      context.Context
	cancel        context.CancelFunc
	owned         sync.WaitGroup
	connections   map[net.Conn]struct{}
	stopOnce      sync.Once
	failure       error
}

// New constructs a stopped LAN manager.
func New(config Config) (*Manager, error) {
	config.HubID = strings.TrimSpace(config.HubID)
	if config.HubID == "" {
		return nil, errors.New("LAN Hub ID is required")
	}
	if config.PeerAddress == "" {
		config.PeerAddress = defaultPeerAddress
	}
	if config.DiscoveryGroup == "" {
		config.DiscoveryGroup = defaultDiscoveryGroup
	}
	if config.DiscoveryPort == 0 {
		config.DiscoveryPort = defaultDiscoveryPort
	}
	if config.DiscoveryPort < 1 || config.DiscoveryPort > 65535 {
		return nil, errors.New("LAN discovery port must be between 1 and 65535")
	}
	discoveryIP := net.ParseIP(config.DiscoveryGroup)
	if discoveryIP == nil || discoveryIP.To4() == nil || !discoveryIP.IsMulticast() {
		return nil, errors.New("LAN discovery group must be an IPv4 multicast address")
	}
	if config.ProtocolVersion == "" {
		config.ProtocolVersion = "1"
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate LAN instance nonce: %w", err)
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &Manager{
		config:   config,
		lifetime: lifetime, cancel: cancel, connections: make(map[net.Conn]struct{}),
		peers:         make(map[string]*peerEntry),
		sessions:      make(map[string]*peerSession),
		dialing:       make(map[string]struct{}),
		messages:      make(chan wire.Envelope, 256),
		errors:        make(chan error, 1),
		instanceNonce: hex.EncodeToString(nonce),
	}, nil
}

// ConfigureRuntime initializes key, identity, and listen address directly
// without opening network sockets. Useful for in-memory pipe session tests.
func (m *Manager) ConfigureRuntime(key string, keyRevision uint64, localIdentity identity.KeyPair, listenAddr string) {
	m.mu.Lock()
	m.key = key
	m.keyRevision = keyRevision
	m.localIdentity = localIdentity
	m.listenAddr = listenAddr
	m.mu.Unlock()
}

// ActiveSessionCount returns the number of currently active peer sessions.
func (m *Manager) ActiveSessionCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.sessions)
}

func (m *Manager) setPeerView(value PeerView) {
	now := time.Now().UTC()
	if value.LastSeenAt == nil {
		value.LastSeenAt = &now
	}
	m.mu.Lock()
	m.peers[value.HubID] = &peerEntry{view: value}
	m.mu.Unlock()
	if m.config.Events != nil {
		m.config.Events.PublishResource(event.ResourceEvent{
			EventID:      string(identity.NewEventID()),
			Type:         "peer.updated",
			ResourceType: "peer",
			ResourceID:   value.HubID,
			OccurredAt:   now,
		})
	}
}

func (m *Manager) upsertPeer(ctx context.Context, value PeerView) error {
	now := time.Now().UTC()
	if value.LastSeenAt == nil {
		value.LastSeenAt = &now
	}
	if m.config.Peers != nil && value.ConnectionState == StateAuthenticated && value.PersonID != "" && value.DeviceID != "" {
		if err := m.config.Peers.UpsertDiscoveredPeer(context.WithoutCancel(ctx), value); err != nil {
			return fmt.Errorf("persist discovered peer %s: %w", value.HubID, err)
		}
	}
	m.setPeerView(value)
	return nil
}

func (m *Manager) markOffline(ctx context.Context, hubID string) error {
	now := time.Now().UTC()
	m.mu.Lock()
	value, ok := m.peers[hubID]
	if ok {
		value.view.Status = "offline"
		value.view.NetworkStatus = "disconnected"
		value.view.ConnectionState = StateDisconnected
	}
	m.mu.Unlock()
	if ok && m.config.Events != nil {
		m.config.Events.PublishResource(event.ResourceEvent{
			EventID:      string(identity.NewEventID()),
			Type:         "peer.updated",
			ResourceType: "peer",
			ResourceID:   hubID,
			OccurredAt:   now,
		})
	}
	if m.config.Peers != nil {
		if err := m.config.Peers.MarkDiscoveredPeerOffline(context.WithoutCancel(ctx), hubID); err != nil {
			return fmt.Errorf("mark discovered peer %s offline: %w", hubID, err)
		}
	}
	return nil
}

func (m *Manager) markOfflineAndReport(ctx context.Context, hubID string) {
	if err := m.markOffline(ctx, hubID); err != nil {
		m.reportError(err)
	}
}

// Errors returns the first fatal background error from the LAN manager.
func (m *Manager) Errors() <-chan error { return m.errors }

// ReportError records the first fatal background error reported by a worker.
func (m *Manager) ReportError(err error) { m.reportError(err) }

func (m *Manager) reportError(err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	m.failure = errors.Join(m.failure, err)
	m.mu.Unlock()
	m.errorOnce.Do(func() { m.errors <- err })
}

// Connection returns the current LAN discovery configuration and visible peers.
func (m *Manager) Connection(_ context.Context) (ConnectionInfo, error) {
	m.mu.RLock()
	key, revision, addr := m.key, m.keyRevision, m.listenAddr
	items := make([]PeerView, 0, len(m.peers))
	for _, value := range m.peers {
		items = append(items, value.view)
	}
	m.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].DisplayName < items[j].DisplayName })
	fp := ""
	if key != "" {
		fp = fingerprint(key)
	}
	return ConnectionInfo{
		Enabled:           key != "",
		KeyConfigured:     key != "",
		KeyFingerprint:    fp,
		DiscoveryAddress:  net.JoinHostPort(m.config.DiscoveryGroup, strconv.Itoa(m.config.DiscoveryPort)),
		PeerListenAddress: addr,
		Revision:          revision,
		Peers:             items,
	}, nil
}

// UpdateKey persists a key and closes sessions from the previous namespace.
func (m *Manager) UpdateKey(ctx context.Context, key string) (ConnectionInfo, error) {
	key = strings.TrimSpace(key)
	if err := ValidateNetworkSecret(key); err != nil {
		return ConnectionInfo{}, err
	}
	return m.resetNamespace(ctx, key)
}

// ClearKey disables LAN discovery and tears down all active sessions.
func (m *Manager) ClearKey(ctx context.Context) (ConnectionInfo, error) {
	return m.resetNamespace(ctx, "")
}

func (m *Manager) resetNamespace(ctx context.Context, nextKey string) (ConnectionInfo, error) {
	if err := m.config.KeyStore.SetConnectionKey(ctx, nextKey); err != nil {
		return ConnectionInfo{}, err
	}
	m.mu.Lock()
	m.key, m.keyRevision = nextKey, m.keyRevision+1
	oldPeers := make([]string, 0, len(m.peers))
	for hubID := range m.peers {
		oldPeers = append(oldPeers, hubID)
	}
	connections := make([]net.Conn, 0, len(m.sessions))
	for hubID, session := range m.sessions {
		connections = append(connections, session.conn)
		delete(m.sessions, hubID)
	}
	m.peers = make(map[string]*peerEntry)
	m.mu.Unlock()
	for _, conn := range connections {
		m.closeResource(conn)
	}
	if err := m.markPeersOffline(ctx, oldPeers); err != nil {
		return ConnectionInfo{}, err
	}
	return m.Connection(ctx)
}

func (m *Manager) markPeersOffline(ctx context.Context, hubIDs []string) error {
	if m.config.Peers == nil {
		return nil
	}
	for _, hubID := range hubIDs {
		if err := m.config.Peers.MarkDiscoveredPeerOffline(context.WithoutCancel(ctx), hubID); err != nil {
			return fmt.Errorf("mark discovered peer %s offline: %w", hubID, err)
		}
	}
	return nil
}

func fingerprint(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])[:16]
}
