// Package lan implements RelayA's local-network discovery and peer channel.
// Discovery is a small UDP multicast beacon; application traffic uses a
// separate authenticated and encrypted TCP stream so the REST API remains
// loopback-only.
package lan

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/wire"
)

const (
	defaultDiscoveryGroup = "239.255.90.65"
	defaultDiscoveryPort  = 39191
	defaultPeerAddress    = "0.0.0.0:39192"
	beaconInterval        = 3 * time.Second
	peerTimeout           = 18 * time.Second
)

// KeyStore is the narrow persistence contract required by Manager.
type KeyStore interface {
	ConnectionKey(context.Context) (string, uint64, error)
	SetConnectionKey(context.Context, string) error
}

// PeerStore persists the presence projection so the Team page sees the same
// nodes as the Settings connection panel.
type PeerStore interface {
	UpsertDiscoveredPeer(context.Context, application.ConnectionPeerView) error
	MarkDiscoveredPeerOffline(context.Context, string) error
}

// Config identifies this RelayA instance and configures the LAN endpoints.
type Config struct {
	KeyStore        KeyStore
	HubID           string
	PersonID        string
	DeviceID        string
	DisplayName     string
	DeviceName      string
	AppVersion      string
	ProtocolVersion string
	PeerAddress     string
	AdvertiseHost   string
	DiscoveryGroup  string
	DiscoveryPort   int
	Events          application.ResourceEventPublisher
	Peers           PeerStore
}

type beacon struct {
	Magic       string `json:"magic"`
	Version     string `json:"version"`
	HubID       string `json:"hub_id"`
	PersonID    string `json:"person_id"`
	DeviceID    string `json:"device_id"`
	DisplayName string `json:"display_name"`
	DeviceName  string `json:"device_name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Fingerprint string `json:"fingerprint"`
	AppVersion  string `json:"app_version"`
	SentAt      string `json:"sent_at"`
}

type frame struct {
	Magic       string          `json:"magic"`
	Version     string          `json:"version"`
	Type        string          `json:"type"`
	HubID       string          `json:"hub_id"`
	PersonID    string          `json:"person_id"`
	DeviceID    string          `json:"device_id"`
	DisplayName string          `json:"display_name"`
	DeviceName  string          `json:"device_name"`
	Host        string          `json:"host"`
	Port        int             `json:"port"`
	Fingerprint string          `json:"fingerprint"`
	AppVersion  string          `json:"app_version"`
	Nonce       string          `json:"nonce"`
	Signature   string          `json:"signature"`
	SentAt      string          `json:"sent_at"`
	Payload     json.RawMessage `json:"payload,omitempty"`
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
	config   Config
	mu       sync.RWMutex
	key      string
	keyRev   uint64
	peers    map[string]*peer
	sess     map[string]*peerSession
	messages chan wire.Envelope
	listen   net.Listener
	udp      *net.UDPConn
	addr     string
	started  bool
}

// New constructs a stopped LAN manager.
func New(config Config) *Manager {
	if config.PeerAddress == "" {
		config.PeerAddress = defaultPeerAddress
	}
	if config.DiscoveryGroup == "" {
		config.DiscoveryGroup = defaultDiscoveryGroup
	}
	if config.DiscoveryPort == 0 {
		config.DiscoveryPort = defaultDiscoveryPort
	}
	if config.ProtocolVersion == "" {
		config.ProtocolVersion = "1"
	}
	return &Manager{config: config, peers: make(map[string]*peer), sess: make(map[string]*peerSession), messages: make(chan wire.Envelope, 256)}
}

// Start begins the TCP peer listener and UDP multicast subscription.
func (m *Manager) Start(ctx context.Context) error {
	if m.config.KeyStore == nil {
		return errors.New("LAN key store is required")
	}
	key, revision, err := m.config.KeyStore.ConnectionKey(ctx)
	if err != nil {
		return fmt.Errorf("load LAN connection key: %w", err)
	}
	listener, err := net.Listen("tcp", m.config.PeerAddress)
	if err != nil {
		return fmt.Errorf("listen LAN peer endpoint: %w", err)
	}
	udp, err := net.ListenMulticastUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(m.config.DiscoveryGroup), Port: m.config.DiscoveryPort})
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("listen LAN discovery: %w", err)
	}
	m.mu.Lock()
	m.key, m.keyRev, m.listen, m.udp, m.addr, m.started = key, revision, listener, udp, listener.Addr().String(), true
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
			continue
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
			continue
		}
		var value beacon
		if json.Unmarshal(buffer[:n], &value) != nil || value.Magic != "RelayA" || value.Version != "1" || value.HubID == m.config.HubID {
			continue
		}
		m.mu.RLock()
		key, started := m.key, m.started
		m.mu.RUnlock()
		if !started || key == "" || value.Fingerprint != fingerprint(key) || value.Host == "" || value.Port < 1 {
			continue
		}
		seen := parseTime(value.SentAt)
		latency := int(time.Since(seen).Milliseconds())
		if latency < 0 {
			latency = 0
		}
		m.upsertPeer(application.ConnectionPeerView{HubID: value.HubID, PersonID: value.PersonID, DeviceID: value.DeviceID, DisplayName: value.DisplayName, DeviceName: value.DeviceName, Address: value.Host, Port: value.Port, Status: "online", NetworkStatus: "connected", LatencyMS: latency, AppVersion: value.AppVersion, ProtocolVersion: value.Version, LastSeenAt: timePtr(time.Now().UTC())})
		m.ensureSession(ctx, value)
	}
}

func (m *Manager) beaconLoop(ctx context.Context) {
	ticker := time.NewTicker(beaconInterval)
	defer ticker.Stop()
	for {
		m.broadcastBeacon()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) broadcastBeacon() {
	m.mu.RLock()
	key, udp, addr := m.key, m.udp, m.addr
	m.mu.RUnlock()
	if key == "" || udp == nil {
		return
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return
	}
	var peerPort int
	_, _ = fmt.Sscanf(port, "%d", &peerPort)
	host := m.config.AdvertiseHost
	if host == "" {
		host = localIPv4()
	}
	value, _ := json.Marshal(beacon{Magic: "RelayA", Version: "1", HubID: m.config.HubID, PersonID: m.config.PersonID, DeviceID: m.config.DeviceID, DisplayName: m.config.DisplayName, DeviceName: m.config.DeviceName, Host: host, Port: peerPort, Fingerprint: fingerprint(key), AppVersion: m.config.AppVersion, SentAt: time.Now().UTC().Format(time.RFC3339Nano)})
	_, _ = udp.WriteToUDP(value, &net.UDPAddr{IP: net.ParseIP(m.config.DiscoveryGroup), Port: m.config.DiscoveryPort})
}

func (m *Manager) ensureSession(ctx context.Context, value beacon) {
	// Only the lexicographically smaller HubID dials. This deterministic rule
	// prevents both peers from opening competing TCP sessions at once.
	if m.config.HubID >= value.HubID {
		return
	}
	m.mu.RLock()
	_, exists := m.sess[value.HubID]
	m.mu.RUnlock()
	if exists {
		return
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(value.Host, fmt.Sprintf("%d", value.Port)), 2*time.Second)
	if err != nil {
		return
	}
	go m.handleSession(ctx, conn, true, &value)
}

func (m *Manager) handleSession(ctx context.Context, conn net.Conn, outbound bool, remote *beacon) {
	defer conn.Close()
	m.mu.RLock()
	key := m.key
	m.mu.RUnlock()
	if key == "" {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	encoder := json.NewEncoder(conn)
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return
	}
	nonce := hex.EncodeToString(nonceBytes)
	hello := frame{Magic: "RelayA", Version: "1", Type: "hello", HubID: m.config.HubID, PersonID: m.config.PersonID, DeviceID: m.config.DeviceID, DisplayName: m.config.DisplayName, DeviceName: m.config.DeviceName, Host: m.advertisedHost(), Port: m.peerPort(), Fingerprint: fingerprint(key), Nonce: nonce, AppVersion: m.config.AppVersion, SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
	hello.Signature = sign(key, hello)
	if outbound {
		if err := encoder.Encode(hello); err != nil {
			return
		}
	}
	var incoming frame
	line, readErr := reader.ReadBytes('\n')
	if readErr != nil || json.Unmarshal(bytes.TrimSpace(line), &incoming) != nil || incoming.Magic != "RelayA" || incoming.Type != "hello" || incoming.Fingerprint != fingerprint(key) || !verify(key, incoming) {
		return
	}
	if !outbound {
		if err := encoder.Encode(hello); err != nil {
			return
		}
	}
	if remote == nil {
		remote = &beacon{HubID: incoming.HubID, PersonID: incoming.PersonID, DeviceID: incoming.DeviceID, DisplayName: incoming.DisplayName, DeviceName: incoming.DeviceName, Host: incoming.Host, Port: incoming.Port, Version: incoming.Version, AppVersion: incoming.AppVersion}
	}
	peerHost, peerPort, peerAppVersion := incoming.Host, incoming.Port, incoming.AppVersion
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
	view := application.ConnectionPeerView{HubID: incoming.HubID, PersonID: incoming.PersonID, DeviceID: incoming.DeviceID, DisplayName: incoming.DisplayName, DeviceName: incoming.DeviceName, Address: peerHost, Port: peerPort, Status: "online", NetworkStatus: "connected", AppVersion: peerAppVersion, ProtocolVersion: incoming.Version, LastSeenAt: timePtr(time.Now().UTC())}
	m.upsertPeer(view)
	secure := newSecureCodec(key)
	secure.conn = conn
	session := &peerSession{conn: conn, secure: secure}
	m.mu.Lock()
	if old := m.sess[incoming.HubID]; old != nil && old.conn != conn {
		_ = old.conn.Close()
	}
	m.sess[incoming.HubID] = session
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.sess[incoming.HubID] == session {
			delete(m.sess, incoming.HubID)
		}
		m.mu.Unlock()
	}()

	go m.writeHeartbeats(ctx, secure, key)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(peerTimeout))
		message, err := secure.read(reader)
		if err != nil {
			m.markOffline(incoming.HubID)
			return
		}
		if message.Type == "heartbeat" && message.HubID == incoming.HubID {
			m.upsertPeer(application.ConnectionPeerView{HubID: incoming.HubID, PersonID: incoming.PersonID, DeviceID: incoming.DeviceID, DisplayName: incoming.DisplayName, DeviceName: incoming.DeviceName, Address: incoming.Host, Port: incoming.Port, Status: "online", NetworkStatus: "connected", AppVersion: incoming.AppVersion, ProtocolVersion: incoming.Version, LastSeenAt: timePtr(time.Now().UTC())})
			continue
		}
		if message.Type != "envelope" || message.HubID != incoming.HubID || len(message.Payload) == 0 {
			continue
		}
		var envelope wire.Envelope
		if err := json.Unmarshal(message.Payload, &envelope); err != nil || envelope.Version == "" || envelope.FromHubID != identity.HubID(incoming.HubID) || envelope.ToHubID != identity.HubID(m.config.HubID) {
			continue
		}
		select {
		case m.messages <- envelope:
		case <-ctx.Done():
			return
		}
	}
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
		envelope.Version = "1"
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
		_ = session.conn.SetWriteDeadline(deadline)
		defer session.conn.SetWriteDeadline(time.Time{})
	}
	return session.secure.write(frame{Magic: "RelayA", Version: "1", Type: "envelope", HubID: m.config.HubID, Fingerprint: fingerprint(m.currentKey()), SentAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload})
}

func (m *Manager) currentKey() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.key
}

func (m *Manager) writeHeartbeats(ctx context.Context, secure *secureCodec, key string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			message := frame{Magic: "RelayA", Version: "1", Type: "heartbeat", HubID: m.config.HubID, PersonID: m.config.PersonID, Fingerprint: fingerprint(key), SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
			if err := secure.write(message); err != nil {
				return
			}
		}
	}
}

// secureCodec encrypts every post-handshake frame with AES-GCM. A fresh random
// nonce is sent with each frame; the shared connection key is never sent.
type secureCodec struct {
	conn net.Conn
	gcm  cipher.AEAD
	mu   sync.Mutex
}

func newSecureCodec(key string) *secureCodec {
	digest := sha256.Sum256([]byte(key))
	block, _ := aes.NewCipher(digest[:])
	gcm, _ := cipher.NewGCM(block)
	return &secureCodec{gcm: gcm}
}

func (c *secureCodec) write(value frame) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := c.gcm.Seal(nil, nonce, payload, nil)
	packet := append(nonce, sealed...)
	if len(packet) > 1024*1024 {
		return errors.New("LAN frame is too large")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return errors.New("LAN secure codec is not attached")
	}
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(packet)))
	if err := writeFull(c.conn, size[:]); err != nil {
		return err
	}
	return writeFull(c.conn, packet)
}

func (c *secureCodec) read(reader io.Reader) (frame, error) {
	var size [4]byte
	if _, err := io.ReadFull(reader, size[:]); err != nil {
		return frame{}, err
	}
	length := binary.BigEndian.Uint32(size[:])
	if length < uint32(c.gcm.NonceSize()) || length > 1024*1024 {
		return frame{}, errors.New("invalid LAN encrypted frame length")
	}
	packet := make([]byte, length)
	if _, err := io.ReadFull(reader, packet); err != nil {
		return frame{}, err
	}
	nonce := packet[:c.gcm.NonceSize()]
	plaintext, err := c.gcm.Open(nil, nonce, packet[c.gcm.NonceSize():], nil)
	if err != nil {
		return frame{}, errors.New("LAN encrypted frame authentication failed")
	}
	var value frame
	if err := json.Unmarshal(plaintext, &value); err != nil {
		return frame{}, err
	}
	return value, nil
}

func writeFull(writer io.Writer, value []byte) error {
	for len(value) > 0 {
		written, err := writer.Write(value)
		if err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		value = value[written:]
	}
	return nil
}

func (m *Manager) upsertPeer(value application.ConnectionPeerView) {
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
	if m.config.Peers != nil {
		_ = m.config.Peers.UpsertDiscoveredPeer(context.Background(), value)
	}
}

func (m *Manager) markOffline(hubID string) {
	now := time.Now().UTC()
	m.mu.Lock()
	value, ok := m.peers[hubID]
	if ok {
		value.view.Status = "offline"
		value.view.NetworkStatus = "disconnected"
	}
	m.mu.Unlock()
	if ok && m.config.Events != nil {
		m.config.Events.PublishResource(application.ResourceEvent{EventID: fmt.Sprintf("peer-%d", now.UnixNano()), Type: "peer.updated", ResourceType: "peer", ResourceID: hubID, OccurredAt: now})
	}
	if m.config.Peers != nil {
		_ = m.config.Peers.MarkDiscoveredPeerOffline(context.Background(), hubID)
	}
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
	if len(key) < 3 || len(key) > 256 {
		return application.ConnectionView{}, fmt.Errorf("connection key must be between 3 and 256 characters: %w", application.ErrInvalidArgument)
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
	m.markPeersOffline(oldPeers)
	return m.Connection(ctx)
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
	m.markPeersOffline(oldPeers)
	return m.Connection(ctx)
}

func (m *Manager) markPeersOffline(hubIDs []string) {
	if m.config.Peers == nil {
		return
	}
	for _, hubID := range hubIDs {
		_ = m.config.Peers.MarkDiscoveredPeerOffline(context.Background(), hubID)
	}
}

func fingerprint(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])[:16]
}

func sign(key string, value frame) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(strings.Join([]string{value.Type, value.HubID, value.PersonID, value.Fingerprint, value.Nonce}, "|")))
	return hex.EncodeToString(mac.Sum(nil))
}

func verify(key string, value frame) bool {
	expected := sign(key, value)
	actual, err := hex.DecodeString(value.Signature)
	if err != nil {
		return false
	}
	expectedBytes, _ := hex.DecodeString(expected)
	return hmac.Equal(expectedBytes, actual)
}

func parseTime(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Now().UTC()
	}
	return parsed
}

func timePtr(value time.Time) *time.Time { return &value }

func localIPv4() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := iface.Addrs()
		for _, address := range addresses {
			ip, _, _ := net.ParseCIDR(address.String())
			if ip != nil && ip.To4() != nil {
				return ip.String()
			}
		}
	}
	return "127.0.0.1"
}

func (m *Manager) advertisedHost() string {
	if m.config.AdvertiseHost != "" {
		return m.config.AdvertiseHost
	}
	return localIPv4()
}

func (m *Manager) peerPort() int {
	m.mu.RLock()
	address := m.addr
	m.mu.RUnlock()
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0
	}
	parsed, _ := strconv.Atoi(port)
	return parsed
}
