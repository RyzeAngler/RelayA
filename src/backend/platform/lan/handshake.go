package lan

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
)

// ErrPeerIdentityChanged indicates a previously trusted Hub presented a different Ed25519 public key.
var ErrPeerIdentityChanged = errors.New("peer identity changed")

const (
	maxHandshakeFrameSize = 64 * 1024
	x25519PublicKeySize   = 32
)

type helloFields struct {
	Version            string `json:"version"`
	Type               string `json:"type"`
	HubID              string `json:"hub_id"`
	Host               string `json:"host"`
	Port               int    `json:"port"`
	AppVersion         string `json:"app_version"`
	Nonce              string `json:"nonce"`
	Challenge          string `json:"challenge"`
	IdentityPublicKey  string `json:"identity_public_key"`
	EphemeralPublicKey string `json:"ephemeral_public_key"`
	SentAt             string `json:"sent_at"`
}

type handshakeResult struct {
	peerHello      Frame
	peerHost       string
	peerPort       int
	peerAppVersion string
	secure         *SecureCodec
}

func (v Frame) signedHelloBytes() ([]byte, error) {
	return json.Marshal(helloFields{
		Version: v.Version, Type: v.Type, HubID: v.HubID, Host: v.Host, Port: v.Port,
		AppVersion: v.AppVersion, Nonce: v.Nonce, Challenge: v.Challenge,
		IdentityPublicKey: v.IdentityPublicKey, EphemeralPublicKey: v.EphemeralPublicKey,
		SentAt: v.SentAt,
	})
}

// ValidateNetworkSecret verifies that key is a 256-bit hex-encoded secret.
func ValidateNetworkSecret(key string) error {
	if len(key) != 64 {
		return fmt.Errorf("%w: connection key must be a 256-bit secret encoded as 64 hexadecimal characters", ErrInvalidKey)
	}
	if _, err := hex.DecodeString(key); err != nil {
		return fmt.Errorf("%w: connection key must contain only hexadecimal characters", ErrInvalidKey)
	}
	return nil
}

func networkSecretBytes(value string) ([]byte, error) {
	if err := ValidateNetworkSecret(value); err != nil {
		return nil, err
	}
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("decode network secret: %w", err)
	}
	return decoded, nil
}

// MembershipProof computes the HMAC-SHA256 network membership proof for a hello frame.
func MembershipProof(secret string, value Frame) (string, error) {
	key, err := networkSecretBytes(secret)
	if err != nil {
		return "", err
	}
	fields, err := value.signedHelloBytes()
	if err != nil {
		return "", fmt.Errorf("encode membership transcript: %w", err)
	}
	mac := hmac.New(sha256.New, key)
	if _, err := mac.Write(append([]byte("relaya-membership-v2\x00"), fields...)); err != nil {
		return "", fmt.Errorf("hash membership transcript: %w", err)
	}
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// IdentitySignature signs a hello frame transcript using the Hub's Ed25519 private key.
func IdentitySignature(privateKey []byte, value Frame) (string, error) {
	if len(privateKey) != ed25519.PrivateKeySize {
		return "", errors.New("local identity private key has invalid length")
	}
	fields, err := value.signedHelloBytes()
	if err != nil {
		return "", fmt.Errorf("encode identity transcript: %w", err)
	}
	signed := append([]byte("relaya-identity-v2\x00"), fields...)
	return hex.EncodeToString(ed25519.Sign(ed25519.PrivateKey(privateKey), signed)), nil
}

func validateIdentity(value identity.KeyPair) error {
	return identity.ValidateKeyPair(value)
}

func validateHello(value Frame, protocolVersion string) error {
	if value.Magic != "RelayA" || value.Version != protocolVersion || value.Type != "hello" || value.HubID == "" || value.Host == "" || value.Port < 1 || value.Port > 65535 || value.Nonce == "" || value.IdentityPublicKey == "" || value.EphemeralPublicKey == "" || value.MembershipProof == "" || value.Signature == "" {
		return errors.New("hello frame fields are invalid")
	}
	sentAt, err := time.Parse(time.RFC3339Nano, value.SentAt)
	if err != nil {
		return fmt.Errorf("hello timestamp is invalid: %w", err)
	}
	if time.Since(sentAt) > HandshakeWindow || time.Until(sentAt) > HandshakeWindow {
		return errors.New("hello frame is outside the handshake time window")
	}
	publicKey, err := hex.DecodeString(value.IdentityPublicKey)
	if err != nil || identity.ValidatePublicKey(publicKey) != nil {
		return errors.New("hello identity public key is invalid")
	}
	ephemeralKey, err := hex.DecodeString(value.EphemeralPublicKey)
	if err != nil || len(ephemeralKey) != x25519PublicKeySize {
		return errors.New("hello ephemeral public key is invalid")
	}
	return nil
}

// AuthenticateHello validates hello freshness, HMAC membership proof, and Ed25519 signature.
func AuthenticateHello(secret string, value Frame, protocolVersion string) ([]byte, error) {
	if err := validateHello(value, protocolVersion); err != nil {
		return nil, err
	}
	publicKey, err := hex.DecodeString(value.IdentityPublicKey)
	if err != nil {
		return nil, fmt.Errorf("decode peer identity public key: %w", err)
	}
	expectedProof, err := MembershipProof(secret, value)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal([]byte(expectedProof), []byte(value.MembershipProof)) {
		return nil, errors.New("peer membership proof is invalid")
	}
	fields, err := value.signedHelloBytes()
	if err != nil {
		return nil, fmt.Errorf("encode peer identity transcript: %w", err)
	}
	actualSignature, err := hex.DecodeString(value.Signature)
	if err != nil || !ed25519.Verify(ed25519.PublicKey(publicKey), append([]byte("relaya-identity-v2\x00"), fields...), actualSignature) {
		return nil, errors.New("peer identity signature is invalid")
	}
	return publicKey, nil
}

func readHandshakeFrame(reader *bufio.Reader) (Frame, error) {
	line := make([]byte, 0, 4096)
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > maxHandshakeFrameSize {
			return Frame{}, errors.New("hello frame exceeds the maximum size")
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return Frame{}, err
		}
		var value Frame
		if err := json.Unmarshal(bytes.TrimSpace(line), &value); err != nil {
			return Frame{}, fmt.Errorf("decode hello frame: %w", err)
		}
		return value, nil
	}
}

func (m *Manager) performHandshake(ctx context.Context, conn net.Conn, reader *bufio.Reader, encoder *json.Encoder, outbound bool, remote *Beacon, key string, localIdentity identity.KeyPair) (*handshakeResult, error) {
	localHello, localEphemeral, err := m.newHello("", nil, key)
	if err != nil {
		return nil, err
	}
	if outbound {
		if err := encoder.Encode(localHello); err != nil {
			return nil, err
		}
	}
	incoming, err := readHandshakeFrame(reader)
	if err != nil || incoming.HubID == m.config.HubID {
		return nil, errors.New("invalid peer hello")
	}
	if remote != nil && remote.HubID != incoming.HubID {
		return nil, errors.New("peer hello hub mismatch")
	}
	if _, err := m.authenticateAndTrust(ctx, key, incoming); err != nil {
		return nil, err
	}
	peerHello := incoming
	var confirmation Frame
	if outbound {
		if peerHello.Challenge != localHello.Nonce {
			return nil, errors.New("peer challenge mismatch")
		}
		confirmation, err = m.buildConfirmation(localHello, peerHello.Nonce, key, localIdentity.PrivateKey)
		if err != nil {
			return nil, err
		}
		if err := encoder.Encode(confirmation); err != nil {
			return nil, err
		}
		if confirmation.HubID != localHello.HubID || confirmation.Challenge != peerHello.Nonce || !sameHelloIdentity(confirmation, localHello) || confirmation.Nonce == "" {
			return nil, errors.New("invalid outbound confirmation")
		}
	} else {
		if peerHello.Challenge != "" {
			return nil, errors.New("unexpected challenge on initial peer hello")
		}
		localHello.Challenge = peerHello.Nonce
		localHello.MembershipProof, err = MembershipProof(key, localHello)
		if err != nil {
			return nil, err
		}
		localHello.Signature, err = IdentitySignature(localIdentity.PrivateKey, localHello)
		if err != nil {
			return nil, err
		}
		if err := encoder.Encode(localHello); err != nil {
			return nil, err
		}
		confirmation, err = readHandshakeFrame(reader)
		if err != nil {
			return nil, err
		}
		if _, err := m.authenticateAndTrust(ctx, key, confirmation); err != nil {
			return nil, err
		}
		if confirmation.HubID != peerHello.HubID || confirmation.Challenge != localHello.Nonce || !sameHelloIdentity(confirmation, peerHello) || confirmation.Nonce == "" {
			return nil, errors.New("invalid peer confirmation")
		}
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
		return nil, err
	}
	shared, err := localEphemeral.ECDH(peerEphemeral)
	if err != nil {
		return nil, err
	}
	sessionKey, err := DeriveSessionKey(key, shared, initiator, responder, confirmation)
	if err != nil {
		return nil, err
	}
	secure, err := NewSecureCodec(sessionKey, m.config.HubID, peerHello.HubID, m.config.ProtocolVersion, conn)
	if err != nil {
		return nil, err
	}
	return &handshakeResult{
		peerHello:      peerHello,
		peerHost:       peerHost,
		peerPort:       peerPort,
		peerAppVersion: peerAppVersion,
		secure:         secure,
	}, nil
}

func (m *Manager) buildConfirmation(localHello Frame, peerNonce, key string, privateKey []byte) (Frame, error) {
	confirmation := localHello
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return Frame{}, err
	}
	confirmation.Nonce = hex.EncodeToString(nonceBytes)
	confirmation.Challenge = peerNonce
	var err error
	confirmation.MembershipProof, err = MembershipProof(key, confirmation)
	if err != nil {
		return Frame{}, err
	}
	confirmation.Signature, err = IdentitySignature(privateKey, confirmation)
	if err != nil {
		return Frame{}, err
	}
	return confirmation, nil
}

func (m *Manager) newHello(challenge string, ephemeral *ecdh.PrivateKey, secret string) (Frame, *ecdh.PrivateKey, error) {
	if ephemeral == nil {
		var err error
		ephemeral, err = ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return Frame{}, nil, fmt.Errorf("generate ephemeral key: %w", err)
		}
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return Frame{}, nil, fmt.Errorf("generate handshake nonce: %w", err)
	}
	m.mu.RLock()
	local := m.localIdentity
	m.mu.RUnlock()
	host, err := m.advertisedHost()
	if err != nil {
		return Frame{}, nil, fmt.Errorf("resolve LAN advertised host: %w", err)
	}
	port, err := m.peerPort()
	if err != nil {
		return Frame{}, nil, err
	}
	value := Frame{
		Magic:              "RelayA",
		Version:            m.config.ProtocolVersion,
		Type:               "hello",
		HubID:              m.config.HubID,
		Host:               host,
		Port:               port,
		AppVersion:         m.config.AppVersion,
		Nonce:              hex.EncodeToString(nonceBytes),
		Challenge:          challenge,
		IdentityPublicKey:  hex.EncodeToString(local.PublicKey),
		EphemeralPublicKey: hex.EncodeToString(ephemeral.PublicKey().Bytes()),
		SentAt:             time.Now().UTC().Format(time.RFC3339Nano),
	}
	value.MembershipProof, err = MembershipProof(secret, value)
	if err != nil {
		return Frame{}, nil, err
	}
	value.Signature, err = IdentitySignature(local.PrivateKey, value)
	if err != nil {
		return Frame{}, nil, err
	}
	return value, ephemeral, nil
}

func (m *Manager) authenticateAndTrust(ctx context.Context, secret string, value Frame) ([]byte, error) {
	publicKey, err := AuthenticateHello(secret, value, m.config.ProtocolVersion)
	if err != nil {
		return nil, err
	}
	trusted, found, err := m.config.KeyStore.TrustedPeerIdentity(ctx, value.HubID)
	if err != nil {
		return nil, fmt.Errorf("load peer identity %s: %w", value.HubID, err)
	}
	if found && !bytes.Equal(trusted, publicKey) {
		return nil, fmt.Errorf("%w: %s", ErrPeerIdentityChanged, value.HubID)
	}
	if err := m.config.KeyStore.TrustPeerIdentity(ctx, value.HubID, publicKey); err != nil {
		return nil, fmt.Errorf("trust peer identity %s: %w", value.HubID, err)
	}
	return publicKey, nil
}

// DeriveSessionKey derives a 256-bit symmetric session key bound to the full
// three-frame handshake transcript and the shared network secret.
func DeriveSessionKey(secret string, shared []byte, initiator, responder, confirmation Frame) ([]byte, error) {
	secretBytes, err := networkSecretBytes(secret)
	if err != nil {
		return nil, err
	}
	transcript := bytes.NewBufferString("relaya-session-v2\x00")
	for _, value := range []Frame{initiator, responder, confirmation} {
		fields, err := value.signedHelloBytes()
		if err != nil {
			return nil, fmt.Errorf("encode session transcript: %w", err)
		}
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(fields)))
		if _, err := transcript.Write(size[:]); err != nil {
			return nil, fmt.Errorf("write session transcript length: %w", err)
		}
		if _, err := transcript.Write(fields); err != nil {
			return nil, fmt.Errorf("write session transcript: %w", err)
		}
	}
	key, err := hkdf.Key(sha256.New, shared, secretBytes, transcript.String(), 32)
	if err != nil {
		return nil, fmt.Errorf("derive session key: %w", err)
	}
	return key, nil
}

func parseEphemeralPublicKey(value Frame) (*ecdh.PublicKey, error) {
	encoded, err := hex.DecodeString(value.EphemeralPublicKey)
	if err != nil {
		return nil, fmt.Errorf("decode peer ephemeral public key: %w", err)
	}
	return ecdh.X25519().NewPublicKey(encoded)
}

func sameHelloIdentity(left, right Frame) bool {
	return left.HubID == right.HubID && left.IdentityPublicKey == right.IdentityPublicKey && left.EphemeralPublicKey == right.EphemeralPublicKey
}
