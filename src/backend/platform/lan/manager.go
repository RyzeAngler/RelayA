// Package lan implements RelayA's local-network discovery and peer channel.
// Discovery is a small UDP multicast beacon; application traffic uses a
// separate authenticated and encrypted TCP stream so the REST API remains
// loopback-only.
package lan

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/wire"
	"github.com/relaya/relaya/src/backend/pkg/hubprotocol"
)

const (
	defaultDiscoveryGroup = "239.255.90.65"
	defaultDiscoveryPort  = 39191
	defaultPeerAddress    = "0.0.0.0:39192"
	beaconInterval        = 3 * time.Second
	discoveryWindow       = 15 * time.Second
	handshakeWindow       = 30 * time.Second
	peerTimeout           = 18 * time.Second
)

// KeyStore is the narrow persistence contract required by Manager.
type KeyStore interface {
	ConnectionKey(context.Context) (string, uint64, error)
	SetConnectionKey(context.Context, string) error
	LocalIdentity(context.Context) (identity.KeyPair, error)
	TrustedPeerIdentity(context.Context, string) ([]byte, bool, error)
	TrustPeerIdentity(context.Context, string, []byte) error
	NextSnapshotRevision(context.Context, identity.HubID) (uint64, error)
}

// PeerStore persists the presence projection so the Team page sees the same
// nodes as the Settings connection panel.
type PeerStore interface {
	UpsertDiscoveredPeer(context.Context, application.ConnectionPeerView) error
	ApplyPeerSnapshot(context.Context, profile.PeerSnapshot, application.ConnectionPeerView) (bool, error)
	MarkDiscoveredPeerOffline(context.Context, string) error
}

// SnapshotProvider builds the local identity and shared Agent projection sent
// only after a peer session has been authenticated.
type SnapshotProvider interface {
	LocalPeerSnapshot(context.Context) (profile.PeerSnapshot, error)
}

// Config identifies this RelayA instance and configures the LAN endpoints.
type Config struct {
	KeyStore        KeyStore
	HubID           string
	AppVersion      string
	ProtocolVersion string
	PeerAddress     string
	AdvertiseHost   string
	DiscoveryGroup  string
	DiscoveryPort   int
	Events          application.ResourceEventPublisher
	Peers           PeerStore
	Snapshot        SnapshotProvider
}

type beacon struct {
	Magic         string `json:"magic"`
	Version       string `json:"version"`
	HubID         string `json:"hub_id"`
	InstanceNonce string `json:"instance_nonce"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	AppVersion    string `json:"app_version"`
	SentAt        string `json:"sent_at"`
}

type frame struct {
	Magic              string          `json:"magic"`
	Version            string          `json:"version"`
	Type               string          `json:"type"`
	HubID              string          `json:"hub_id"`
	Host               string          `json:"host"`
	Port               int             `json:"port"`
	AppVersion         string          `json:"app_version"`
	Nonce              string          `json:"nonce"`
	Challenge          string          `json:"challenge,omitempty"`
	IdentityPublicKey  string          `json:"identity_public_key"`
	EphemeralPublicKey string          `json:"ephemeral_public_key"`
	MembershipProof    string          `json:"membership_proof"`
	Signature          string          `json:"signature"`
	SentAt             string          `json:"sent_at"`
	Sequence           uint64          `json:"sequence,omitempty"`
	Payload            json.RawMessage `json:"payload,omitempty"`
}

type peerSession struct {
	conn   net.Conn
	secure *secureCodec
}

type peer struct {
	view application.ConnectionPeerView
}

// Manager owns discovery, authenticated peer sessions and the in-memory
// presence projection consumed by the desktop API.
type Manager struct {
	config        Config
	mu            sync.RWMutex
	key           string
	keyRev        uint64
	peers         map[string]*peer
	sess          map[string]*peerSession
	dialing       map[string]struct{}
	messages      chan wire.Envelope
	errors        chan error
	errorOnce     sync.Once
	listen        net.Listener
	udp           *net.UDPConn
	addr          string
	instanceNonce string
	localIdentity identity.KeyPair
	started       bool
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
	return &Manager{config: config, peers: make(map[string]*peer), sess: make(map[string]*peerSession), dialing: make(map[string]struct{}), messages: make(chan wire.Envelope, 256), errors: make(chan error, 1), instanceNonce: hex.EncodeToString(nonce)}, nil
}

// Start begins the TCP peer listener and UDP multicast subscription.
func (m *Manager) Start(ctx context.Context) error {
	if m.config.KeyStore == nil || m.config.Peers == nil || m.config.Snapshot == nil {
		return errors.New("LAN key store, peer store and snapshot provider are required")
	}
	key, revision, err := m.config.KeyStore.ConnectionKey(ctx)
	if err != nil {
		return fmt.Errorf("load LAN connection key: %w", err)
	}
	if key != "" {
		if err := validateNetworkSecret(key); err != nil {
			return fmt.Errorf("load LAN connection key: %w", err)
		}
	}
	localIdentity, err := m.config.KeyStore.LocalIdentity(ctx)
	if err != nil {
		return fmt.Errorf("load LAN installation identity: %w", err)
	}
	if err := validateIdentity(localIdentity); err != nil {
		return fmt.Errorf("load LAN installation identity: %w", err)
	}
	listener, err := net.Listen("tcp", m.config.PeerAddress)
	if err != nil {
		return fmt.Errorf("listen LAN peer endpoint: %w", err)
	}
	if key != "" {
		if _, err := m.advertisedHost(); err != nil {
			_ = listener.Close()
			return fmt.Errorf("resolve LAN advertised host: %w", err)
		}
		if _, err := splitListenerPort(listener.Addr().String()); err != nil {
			_ = listener.Close()
			return err
		}
	}
	udp, err := net.ListenMulticastUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(m.config.DiscoveryGroup), Port: m.config.DiscoveryPort})
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen LAN discovery: %w", err)
	}
	m.mu.Lock()
	m.key, m.keyRev, m.listen, m.udp, m.addr, m.localIdentity, m.started = key, revision, listener, udp, listener.Addr().String(), localIdentity, true
	m.mu.Unlock()
	go m.acceptLoop(ctx, listener)
	go m.discoveryLoop(ctx, udp)
	go m.beaconLoop(ctx)
	go func() {
		<-ctx.Done()
		m.mu.Lock()
		for hubID, session := range m.sess {
			_ = session.conn.Close()
			delete(m.sess, hubID)
		}
		m.started = false
		m.mu.Unlock()
	}()
	return nil
}

func (m *Manager) acceptLoop(ctx context.Context, listener net.Listener) {
	go func() { <-ctx.Done(); _ = listener.Close() }()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			m.reportError(fmt.Errorf("accept LAN peer connection: %w", err))
			return
		}
		go m.handleSession(ctx, conn, false, nil)
	}
}

func (m *Manager) discoveryLoop(ctx context.Context, conn *net.UDPConn) {
	go func() { <-ctx.Done(); _ = conn.Close() }()
	buffer := make([]byte, 8*1024)
	for {
		n, _, err := conn.ReadFromUDP(buffer)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			m.reportError(fmt.Errorf("read LAN discovery packet: %w", err))
			return
		}
		var value beacon
		if json.Unmarshal(buffer[:n], &value) != nil || value.Magic != "RelayA" || value.Version != m.config.ProtocolVersion || value.HubID == m.config.HubID || value.InstanceNonce == "" {
			continue
		}
		m.mu.RLock()
		started := m.started
		m.mu.RUnlock()
		if !started || value.Host == "" || value.Port < 1 {
			continue
		}
		seen, err := time.Parse(time.RFC3339Nano, value.SentAt)
		if err != nil || time.Since(seen) > discoveryWindow || time.Until(seen) > discoveryWindow {
			continue
		}
		latency := int(time.Since(seen).Milliseconds())
		if latency < 0 {
			latency = 0
		}
		m.setPeerView(application.ConnectionPeerView{HubID: value.HubID, Address: value.Host, Port: value.Port, Status: "offline", NetworkStatus: "disconnected", ConnectionState: "discovered", LatencyMS: latency, AppVersion: value.AppVersion, ProtocolVersion: value.Version, LastSeenAt: timePtr(time.Now().UTC())})
		m.ensureSession(ctx, value)
	}
}

func (m *Manager) beaconLoop(ctx context.Context) {
	ticker := time.NewTicker(beaconInterval)
	defer ticker.Stop()
	for {
		if err := m.broadcastBeacon(); err != nil {
			m.reportError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) broadcastBeacon() error {
	m.mu.RLock()
	key, udp, addr := m.key, m.udp, m.addr
	m.mu.RUnlock()
	if key == "" || udp == nil {
		return nil
	}
	peerPort, err := splitListenerPort(addr)
	if err != nil {
		return err
	}
	host := m.config.AdvertiseHost
	if host == "" {
		host, err = localIPv4()
		if err != nil {
			return fmt.Errorf("resolve LAN advertised host: %w", err)
		}
	}
	value, err := json.Marshal(beacon{Magic: "RelayA", Version: m.config.ProtocolVersion, HubID: m.config.HubID, InstanceNonce: m.instanceNonce, Host: host, Port: peerPort, AppVersion: m.config.AppVersion, SentAt: time.Now().UTC().Format(time.RFC3339Nano)})
	if err != nil {
		return fmt.Errorf("encode LAN discovery beacon: %w", err)
	}
	if _, err := udp.WriteToUDP(value, &net.UDPAddr{IP: net.ParseIP(m.config.DiscoveryGroup), Port: m.config.DiscoveryPort}); err != nil {
		return fmt.Errorf("send LAN discovery beacon: %w", err)
	}
	return nil
}

func (m *Manager) ensureSession(ctx context.Context, value beacon) {
	// Only the lexicographically smaller HubID dials. This deterministic rule
	// prevents both peers from opening competing TCP sessions at once.
	if m.config.HubID >= value.HubID {
		return
	}
	m.mu.RLock()
	_, exists := m.sess[value.HubID]
	_, pending := m.dialing[value.HubID]
	dialKey := m.key
	m.mu.RUnlock()
	if exists || pending {
		return
	}
	m.mu.Lock()
	if _, exists := m.sess[value.HubID]; exists {
		m.mu.Unlock()
		return
	}
	if _, pending := m.dialing[value.HubID]; pending {
		m.mu.Unlock()
		return
	}
	m.dialing[value.HubID] = struct{}{}
	m.mu.Unlock()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(value.Host, fmt.Sprintf("%d", value.Port)), 2*time.Second)
	if err != nil {
		m.mu.Lock()
		delete(m.dialing, value.HubID)
		m.mu.Unlock()
		return
	}
	m.mu.RLock()
	keyStillCurrent := m.key == dialKey
	m.mu.RUnlock()
	if !keyStillCurrent {
		_ = conn.Close()
		m.mu.Lock()
		delete(m.dialing, value.HubID)
		m.mu.Unlock()
		return
	}
	go m.handleSession(ctx, conn, true, &value)
}

func (m *Manager) handleSession(ctx context.Context, conn net.Conn, outbound bool, remote *beacon) {
	defer conn.Close()
	if outbound && remote != nil {
		defer func() {
			m.mu.Lock()
			delete(m.dialing, remote.HubID)
			m.mu.Unlock()
		}()
	}
	m.mu.RLock()
	key, localIdentity := m.key, m.localIdentity
	m.mu.RUnlock()
	if key == "" || validateIdentity(localIdentity) != nil {
		return
	}
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	reader := bufio.NewReader(conn)
	encoder := json.NewEncoder(conn)
	localHello, localEphemeral, err := m.newHello("", nil, key)
	if err != nil {
		return
	}
	if outbound {
		if err := encoder.Encode(localHello); err != nil {
			return
		}
	}
	var incoming frame
	incoming, err = readHandshakeFrame(reader)
	if err != nil || incoming.HubID == m.config.HubID {
		return
	}
	if remote != nil && remote.HubID != incoming.HubID {
		return
	}
	if _, err := m.authenticateAndTrust(ctx, key, incoming); err != nil {
		return
	}
	peerHello := incoming
	var confirmation frame
	if outbound {
		if peerHello.Challenge != localHello.Nonce {
			return
		}
		confirmation = localHello
		confirmationNonceBytes := make([]byte, 16)
		if _, err := rand.Read(confirmationNonceBytes); err != nil {
			return
		}
		confirmation.Nonce = hex.EncodeToString(confirmationNonceBytes)
		confirmation.Challenge = peerHello.Nonce
		confirmation.MembershipProof, err = membershipProof(key, confirmation)
		if err != nil {
			return
		}
		confirmation.Signature, err = identitySignature(localIdentity.PrivateKey, confirmation)
		if err != nil {
			return
		}
		if err := encoder.Encode(confirmation); err != nil {
			return
		}
	} else {
		if peerHello.Challenge != "" {
			return
		}
		localHello.Challenge = peerHello.Nonce
		localHello.MembershipProof, err = membershipProof(key, localHello)
		if err != nil {
			return
		}
		localHello.Signature, err = identitySignature(localIdentity.PrivateKey, localHello)
		if err != nil {
			return
		}
		if err := encoder.Encode(localHello); err != nil {
			return
		}
		confirmation, err = readHandshakeFrame(reader)
		if err != nil {
			return
		}
		if _, err := m.authenticateAndTrust(ctx, key, confirmation); err != nil {
			return
		}
		if confirmation.HubID != peerHello.HubID || confirmation.Challenge != localHello.Nonce || !sameHelloIdentity(confirmation, peerHello) || confirmation.Nonce == "" {
			return
		}
	}
	if outbound {
		if confirmation.HubID != localHello.HubID || confirmation.Challenge != peerHello.Nonce || !sameHelloIdentity(confirmation, localHello) || confirmation.Nonce == "" {
			return
		}
	}
	if remote == nil {
		remote = &beacon{HubID: peerHello.HubID, Host: peerHello.Host, Port: peerHello.Port, Version: peerHello.Version, AppVersion: peerHello.AppVersion}
	}
	peerHost, peerPort, peerAppVersion := peerHello.Host, peerHello.Port, peerHello.AppVersion
	if remote != nil {
		if peerHost == "" {
			peerHost = remote.Host
		}
		if peerPort == 0 {
			peerPort = remote.Port
		}
		if peerAppVersion == "" {
			peerAppVersion = remote.AppVersion
		}
	}
	initiator, responder := peerHello, localHello
	if outbound {
		initiator, responder = localHello, peerHello
	}
	peerEphemeral, err := parseEphemeralPublicKey(peerHello)
	if err != nil {
		return
	}
	shared, err := localEphemeral.ECDH(peerEphemeral)
	if err != nil {
		return
	}
	sessionKey, err := deriveSessionKey(key, shared, initiator, responder, confirmation)
	if err != nil {
		return
	}
	secure, err := newSecureCodec(sessionKey, m.config.HubID, peerHello.HubID, m.config.ProtocolVersion, conn)
	if err != nil {
		return
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}
	view := application.ConnectionPeerView{HubID: peerHello.HubID, Address: peerHost, Port: peerPort, Status: "offline", NetworkStatus: "disconnected", ConnectionState: "handshaking", AppVersion: peerAppVersion, ProtocolVersion: peerHello.Version, LastSeenAt: timePtr(time.Now().UTC())}
	session := &peerSession{conn: conn, secure: secure}
	m.mu.Lock()
	if old := m.sess[peerHello.HubID]; old != nil && old.conn != conn {
		_ = old.conn.Close()
	}
	m.sess[peerHello.HubID] = session
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.sess[peerHello.HubID] == session {
			delete(m.sess, peerHello.HubID)
		}
		m.mu.Unlock()
	}()

	snapshotDone := make(chan error, 1)
	go func() {
		snapshotDone <- m.sendPeerSnapshot(ctx, secure, identity.HubID(peerHello.HubID))
	}()
	localSnapshotSent := false
	peerSnapshotApplied := false
	heartbeatsStarted := false
	finishAuthentication := func() {
		if !localSnapshotSent || !peerSnapshotApplied || heartbeatsStarted {
			return
		}
		view.Status = "online"
		view.NetworkStatus = "connected"
		view.ConnectionState = "authenticated"
		m.setPeerView(view)
		go m.writeHeartbeats(ctx, secure)
		heartbeatsStarted = true
	}
	for {
		select {
		case snapshotErr := <-snapshotDone:
			if snapshotErr != nil {
				if offlineErr := m.markOffline(peerHello.HubID); offlineErr != nil {
					m.reportError(offlineErr)
				}
				return
			}
			localSnapshotSent = true
			finishAuthentication()
		default:
		}
		if err := conn.SetReadDeadline(time.Now().Add(peerTimeout)); err != nil {
			return
		}
		message, err := secure.read(reader)
		if err != nil {
			if offlineErr := m.markOffline(peerHello.HubID); offlineErr != nil {
				m.reportError(offlineErr)
			}
			return
		}
		if message.Type == "heartbeat" && message.HubID == peerHello.HubID {
			if view.ConnectionState != "authenticated" {
				return
			}
			if message.Magic != "RelayA" || message.Version != m.config.ProtocolVersion {
				return
			}
			view.LastSeenAt = timePtr(time.Now().UTC())
			if err := m.upsertPeer(view); err != nil {
				m.reportError(err)
				return
			}
			continue
		}
		if message.Magic != "RelayA" || message.Version != m.config.ProtocolVersion || message.Type != "envelope" || message.HubID != peerHello.HubID || len(message.Payload) == 0 {
			return
		}
		var envelope wire.Envelope
		if err := json.Unmarshal(message.Payload, &envelope); err != nil || envelope.Version != hubprotocol.Version || envelope.FromHubID != identity.HubID(peerHello.HubID) || envelope.ToHubID != identity.HubID(m.config.HubID) {
			return
		}
		if envelope.Type == string(hubprotocol.MessagePeerSnapshot) {
			var snapshot profile.PeerSnapshot
			if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil || snapshot.HubID != identity.HubID(peerHello.HubID) || snapshot.SnapshotRevision == 0 || envelope.AggregateRevision != snapshot.SnapshotRevision {
				if offlineErr := m.markOffline(peerHello.HubID); offlineErr != nil {
					m.reportError(offlineErr)
				}
				return
			}
			authenticatedView := view
			authenticatedView.PersonID = string(snapshot.Person.ID)
			authenticatedView.DeviceID = string(snapshot.Device.ID)
			authenticatedView.DisplayName = snapshot.Person.DisplayName
			authenticatedView.DeviceName = snapshot.Device.Name
			applied, err := m.config.Peers.ApplyPeerSnapshot(ctx, snapshot, authenticatedView)
			if err != nil {
				m.reportError(fmt.Errorf("persist peer snapshot for %s: %w", peerHello.HubID, err))
				if offlineErr := m.markOffline(peerHello.HubID); offlineErr != nil {
					m.reportError(offlineErr)
				}
				return
			}
			if !applied {
				m.mu.RLock()
				current, exists := m.peers[peerHello.HubID]
				m.mu.RUnlock()
				if exists && current.view.ConnectionState == "authenticated" {
					authenticatedView = current.view
					authenticatedView.Address = peerHost
					authenticatedView.Port = peerPort
					authenticatedView.AppVersion = peerAppVersion
					authenticatedView.ProtocolVersion = peerHello.Version
					authenticatedView.LastSeenAt = timePtr(time.Now().UTC())
				}
			}
			view = authenticatedView
			peerSnapshotApplied = true
			finishAuthentication()
			continue
		} else if view.ConnectionState != "authenticated" {
			return
		}
		select {
		case m.messages <- envelope:
		case <-ctx.Done():
			return
		}
	}
}

func (m *Manager) sendPeerSnapshot(ctx context.Context, secure *secureCodec, peerHubID identity.HubID) error {
	snapshot, err := m.config.Snapshot.LocalPeerSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("build local peer snapshot: %w", err)
	}
	revision, err := m.config.KeyStore.NextSnapshotRevision(ctx, identity.HubID(m.config.HubID))
	if err != nil {
		return fmt.Errorf("advance local peer snapshot revision: %w", err)
	}
	snapshot.SnapshotRevision = revision
	snapshot.HubID = identity.HubID(m.config.HubID)
	if snapshot.GeneratedAt.IsZero() {
		snapshot.GeneratedAt = time.Now().UTC()
	}
	envelope, err := hubprotocol.NewEnvelope(identity.HubID(m.config.HubID), peerHubID, hubprotocol.MessagePeerSnapshot, m.config.HubID, "", snapshot.SnapshotRevision, snapshot, snapshot.GeneratedAt)
	if err != nil {
		return fmt.Errorf("encode peer snapshot: %w", err)
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("marshal peer snapshot envelope: %w", err)
	}
	if err := secure.write(frame{Magic: "RelayA", Version: m.config.ProtocolVersion, Type: "envelope", HubID: m.config.HubID, SentAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload}); err != nil {
		return fmt.Errorf("send peer snapshot: %w", err)
	}
	return nil
}

// Messages returns authenticated Hub envelopes received from peer sessions.
func (m *Manager) Messages() <-chan wire.Envelope { return m.messages }

// Send writes one versioned Hub envelope to the authenticated session for the
// target Hub. The secure codec serializes writes with heartbeat traffic.
func (m *Manager) Send(ctx context.Context, hubID identity.HubID, envelope wire.Envelope) error {
	if envelope.ToHubID == "" {
		envelope.ToHubID = hubID
	}
	if envelope.ToHubID != hubID {
		return fmt.Errorf("wire envelope target %s does not match peer %s", envelope.ToHubID, hubID)
	}
	if envelope.FromHubID == "" {
		envelope.FromHubID = identity.HubID(m.config.HubID)
	}
	if envelope.Version == "" {
		envelope.Version = hubprotocol.Version
	}
	if envelope.Version != hubprotocol.Version {
		return fmt.Errorf("unsupported wire envelope version %q", envelope.Version)
	}
	if envelope.ID == "" || envelope.Type == "" {
		return errors.New("wire envelope id and type are required")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	m.mu.RLock()
	session := m.sess[string(hubID)]
	m.mu.RUnlock()
	if session == nil {
		return fmt.Errorf("peer Hub %s is not connected", hubID)
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("encode wire envelope: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := session.conn.SetWriteDeadline(deadline); err != nil {
			return fmt.Errorf("set peer write deadline: %w", err)
		}
		defer func() { _ = session.conn.SetWriteDeadline(time.Time{}) }()
	}
	return session.secure.write(frame{Magic: "RelayA", Version: m.config.ProtocolVersion, Type: "envelope", HubID: m.config.HubID, SentAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload})
}

func (m *Manager) currentKey() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.key
}

func (m *Manager) writeHeartbeats(ctx context.Context, secure *secureCodec) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			message := frame{Magic: "RelayA", Version: m.config.ProtocolVersion, Type: "heartbeat", HubID: m.config.HubID, SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
			if err := secure.write(message); err != nil {
				return
			}
		}
	}
}

func (m *Manager) setPeerView(value application.ConnectionPeerView) {
	now := time.Now().UTC()
	if value.LastSeenAt == nil {
		value.LastSeenAt = &now
	}
	m.mu.Lock()
	m.peers[value.HubID] = &peer{view: value}
	m.mu.Unlock()
	if m.config.Events != nil {
		m.config.Events.PublishResource(application.ResourceEvent{EventID: fmt.Sprintf("peer-%d", now.UnixNano()), Type: "peer.updated", ResourceType: "peer", ResourceID: value.HubID, OccurredAt: now})
	}
}

func (m *Manager) upsertPeer(value application.ConnectionPeerView) error {
	now := time.Now().UTC()
	if value.LastSeenAt == nil {
		value.LastSeenAt = &now
	}
	if m.config.Peers != nil && value.ConnectionState == "authenticated" && value.PersonID != "" && value.DeviceID != "" {
		if err := m.config.Peers.UpsertDiscoveredPeer(context.Background(), value); err != nil {
			return fmt.Errorf("persist discovered peer %s: %w", value.HubID, err)
		}
	}
	m.setPeerView(value)
	return nil
}

func (m *Manager) markOffline(hubID string) error {
	now := time.Now().UTC()
	m.mu.Lock()
	value, ok := m.peers[hubID]
	if ok {
		value.view.Status = "offline"
		value.view.NetworkStatus = "disconnected"
		value.view.ConnectionState = "disconnected"
	}
	m.mu.Unlock()
	if ok && m.config.Events != nil {
		m.config.Events.PublishResource(application.ResourceEvent{EventID: fmt.Sprintf("peer-%d", now.UnixNano()), Type: "peer.updated", ResourceType: "peer", ResourceID: hubID, OccurredAt: now})
	}
	if m.config.Peers != nil {
		if err := m.config.Peers.MarkDiscoveredPeerOffline(context.Background(), hubID); err != nil {
			return fmt.Errorf("mark discovered peer %s offline: %w", hubID, err)
		}
	}
	return nil
}

// Errors returns the first fatal background error from the LAN manager.
func (m *Manager) Errors() <-chan error { return m.errors }

func (m *Manager) reportError(err error) {
	if err == nil {
		return
	}
	m.errorOnce.Do(func() { m.errors <- err })
}

// Connection implements application.ConnectionManager.
func (m *Manager) Connection(ctx context.Context) (application.ConnectionView, error) {
	m.mu.RLock()
	key, revision, addr := m.key, m.keyRev, m.addr
	items := make([]application.ConnectionPeerView, 0, len(m.peers))
	for _, value := range m.peers {
		items = append(items, value.view)
	}
	m.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].DisplayName < items[j].DisplayName })
	fp := ""
	if key != "" {
		fp = fingerprint(key)
	}
	return application.ConnectionView{Enabled: key != "", KeyConfigured: key != "", KeyFingerprint: fp, DiscoveryAddress: net.JoinHostPort(m.config.DiscoveryGroup, fmt.Sprintf("%d", m.config.DiscoveryPort)), PeerListenAddress: addr, Revision: revision, Peers: items}, nil
}

// UpdateKey persists a key and closes sessions from the previous namespace.
func (m *Manager) UpdateKey(ctx context.Context, key string) (application.ConnectionView, error) {
	key = strings.TrimSpace(key)
	if err := validateNetworkSecret(key); err != nil {
		return application.ConnectionView{}, fmt.Errorf("%w: %v", application.ErrInvalidArgument, err)
	}
	if err := m.config.KeyStore.SetConnectionKey(ctx, key); err != nil {
		return application.ConnectionView{}, err
	}
	m.mu.Lock()
	m.key, m.keyRev = key, m.keyRev+1
	oldPeers := make([]string, 0, len(m.peers))
	for hubID := range m.peers {
		oldPeers = append(oldPeers, hubID)
	}
	for hubID, session := range m.sess {
		_ = session.conn.Close()
		delete(m.sess, hubID)
	}
	m.peers = make(map[string]*peer)
	m.mu.Unlock()
	if err := m.markPeersOffline(oldPeers); err != nil {
		return application.ConnectionView{}, err
	}
	return m.Connection(ctx)
}

func validateNetworkSecret(key string) error {
	if len(key) != 64 {
		return errors.New("connection key must be a 256-bit secret encoded as 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(key); err != nil {
		return errors.New("connection key must contain only hexadecimal characters")
	}
	return nil
}

// ClearKey disables LAN discovery and tears down all active sessions.
func (m *Manager) ClearKey(ctx context.Context) (application.ConnectionView, error) {
	if err := m.config.KeyStore.SetConnectionKey(ctx, ""); err != nil {
		return application.ConnectionView{}, err
	}
	m.mu.Lock()
	m.key, m.keyRev = "", m.keyRev+1
	oldPeers := make([]string, 0, len(m.peers))
	for hubID := range m.peers {
		oldPeers = append(oldPeers, hubID)
	}
	for hubID, session := range m.sess {
		_ = session.conn.Close()
		delete(m.sess, hubID)
	}
	m.peers = make(map[string]*peer)
	m.mu.Unlock()
	if err := m.markPeersOffline(oldPeers); err != nil {
		return application.ConnectionView{}, err
	}
	return m.Connection(ctx)
}

func (m *Manager) markPeersOffline(hubIDs []string) error {
	if m.config.Peers == nil {
		return nil
	}
	for _, hubID := range hubIDs {
		if err := m.config.Peers.MarkDiscoveredPeerOffline(context.Background(), hubID); err != nil {
			return fmt.Errorf("mark discovered peer %s offline: %w", hubID, err)
		}
	}
	return nil
}

func fingerprint(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])[:16]
}

func parseTime(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Now().UTC()
	}
	return parsed
}

func timePtr(value time.Time) *time.Time { return &value }

func localIPv4() (string, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			ip, _, err := net.ParseCIDR(address.String())
			if err == nil && ip.To4() != nil {
				return ip.String(), nil
			}
		}
	}
	return "", errors.New("no active non-loopback IPv4 address is available")
}

func (m *Manager) advertisedHost() (string, error) {
	if m.config.AdvertiseHost != "" {
		return m.config.AdvertiseHost, nil
	}
	return localIPv4()
}

func (m *Manager) peerPort() (int, error) {
	m.mu.RLock()
	address := m.addr
	m.mu.RUnlock()
	return splitListenerPort(address)
}

func splitListenerPort(address string) (int, error) {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0, fmt.Errorf("parse LAN peer listener address: %w", err)
	}
	parsed, err := strconv.Atoi(port)
	if err != nil || parsed < 1 || parsed > 65535 {
		return 0, fmt.Errorf("parse LAN peer listener port %q", port)
	}
	return parsed, nil
}
