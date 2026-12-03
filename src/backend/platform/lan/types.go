// Package lan implements Suxuan's local-network discovery and peer channel.
// Discovery is a small UDP multicast beacon; application traffic uses a
// separate authenticated and encrypted TCP stream so the REST API remains
// loopback-only.
package lan

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/profile"
)

const (
	defaultDiscoveryGroup = "239.255.90.65"
	defaultDiscoveryPort  = 39191
	defaultPeerAddress    = "0.0.0.0:39192"
	beaconInterval        = 3 * time.Second
	discoveryWindow       = 15 * time.Second
	// HandshakeWindow is the maximum allowed clock skew for authenticated hello frames.
	HandshakeWindow = 30 * time.Second
	peerTimeout     = 18 * time.Second
)

// ErrInvalidKey indicates a malformed LAN network secret.
var ErrInvalidKey = errors.New("invalid LAN connection key")

// ConnectionState represents the peer channel lifecycle state on the LAN.
type ConnectionState string

const (
	StateDiscovered    ConnectionState = "discovered"
	StateConnecting    ConnectionState = "connecting"
	StateHandshaking   ConnectionState = "handshaking"
	StateAuthenticated ConnectionState = "authenticated"
	StateDisconnected  ConnectionState = "disconnected"
	StateAuthFailed    ConnectionState = "authentication_failed"
)

// PeerView describes a Suxuan peer observed or connected on the local network.
type PeerView struct {
	HubID           string
	PersonID        string
	DeviceID        string
	DisplayName     string
	DeviceName      string
	Address         string
	Port            int
	Status          string
	NetworkStatus   string
	ConnectionState ConnectionState
	LatencyMS       int
	AppVersion      string
	ProtocolVersion string
	LastSeenAt      *time.Time
}

// ConnectionInfo summarizes local LAN discovery configuration and visible peers.
type ConnectionInfo struct {
	Enabled           bool
	KeyConfigured     bool
	KeyFingerprint    string
	DiscoveryAddress  string
	PeerListenAddress string
	Revision          uint64
	Peers             []PeerView
}

// EventPublisher broadcasts UI-facing peer invalidation events.
type EventPublisher interface {
	PublishResource(event.ResourceEvent)
}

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
	UpsertDiscoveredPeer(context.Context, PeerView) error
	ApplyPeerSnapshot(context.Context, profile.PeerSnapshot, PeerView) (bool, error)
	MarkDiscoveredPeerOffline(context.Context, string) error
}

// SnapshotProvider builds the local identity and shared Agent projection sent
// only after a peer session has been authenticated.
type SnapshotProvider interface {
	LocalPeerSnapshot(context.Context) (profile.PeerSnapshot, error)
}

// Config identifies this Suxuan instance and configures the LAN endpoints.
type Config struct {
	KeyStore        KeyStore
	HubID           string
	AppVersion      string
	ProtocolVersion string
	PeerAddress     string
	AdvertiseHost   string
	DiscoveryGroup  string
	DiscoveryPort   int
	Events          EventPublisher
	Peers           PeerStore
	Snapshot        SnapshotProvider
}

// Beacon is the UDP multicast discovery announcement sent by a LAN Hub.
type Beacon struct {
	Magic         string `json:"magic"`
	Version       string `json:"version"`
	HubID         string `json:"hub_id"`
	InstanceNonce string `json:"instance_nonce"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	AppVersion    string `json:"app_version"`
	SentAt        string `json:"sent_at"`
}

// Frame is the wire frame exchanged during LAN handshake and encrypted sessions.
type Frame struct {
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
	secure *SecureCodec
}

type peerEntry struct {
	view PeerView
}
