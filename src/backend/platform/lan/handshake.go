package lan

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"crypto/hkdf"

	"github.com/relaya/relaya/src/backend/domain/identity"
)

var ErrPeerIdentityChanged = errors.New("peer identity changed")

const maxHandshakeFrameSize = 64 * 1024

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

const x25519PublicKeySize = 32

func (v frame) signedHelloBytes() ([]byte, error) {
	return json.Marshal(helloFields{
		Version: v.Version, Type: v.Type, HubID: v.HubID, Host: v.Host, Port: v.Port,
		AppVersion: v.AppVersion, Nonce: v.Nonce, Challenge: v.Challenge,
		IdentityPublicKey: v.IdentityPublicKey, EphemeralPublicKey: v.EphemeralPublicKey,
		SentAt: v.SentAt,
	})
}

func networkSecretBytes(value string) ([]byte, error) {
	if err := validateNetworkSecret(value); err != nil {
		return nil, err
	}
	decoded, err := hex.DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("decode network secret: %w", err)
	}
	return decoded, nil
}

func membershipProof(secret string, value frame) (string, error) {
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

func identitySignature(privateKey []byte, value frame) (string, error) {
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
	if len(value.PrivateKey) != ed25519.PrivateKeySize || len(value.PublicKey) != ed25519.PublicKeySize {
		return errors.New("installation identity key material has invalid length")
	}
	privateKey := ed25519.PrivateKey(value.PrivateKey)
	publicKey, ok := privateKey.Public().(ed25519.PublicKey)
	if !ok || !bytes.Equal(publicKey, value.PublicKey) {
		return errors.New("installation identity public key does not match private key")
	}
	return nil
}

func validateHello(value frame, protocolVersion string) error {
	if value.Magic != "RelayA" || value.Version != protocolVersion || value.Type != "hello" || value.HubID == "" || value.Host == "" || value.Port < 1 || value.Port > 65535 || value.Nonce == "" || value.IdentityPublicKey == "" || value.EphemeralPublicKey == "" || value.MembershipProof == "" || value.Signature == "" {
		return errors.New("hello frame fields are invalid")
	}
	if _, err := time.Parse(time.RFC3339Nano, value.SentAt); err != nil {
		return fmt.Errorf("hello timestamp is invalid: %w", err)
	}
	if sentAt, err := time.Parse(time.RFC3339Nano, value.SentAt); err != nil || time.Since(sentAt) > handshakeWindow || time.Until(sentAt) > handshakeWindow {
		return errors.New("hello frame is outside the handshake time window")
	}
	publicKey, err := hex.DecodeString(value.IdentityPublicKey)
	if err != nil || len(publicKey) != ed25519.PublicKeySize {
		return errors.New("hello identity public key is invalid")
	}
	ephemeralKey, err := hex.DecodeString(value.EphemeralPublicKey)
	if err != nil || len(ephemeralKey) != x25519PublicKeySize {
		return errors.New("hello ephemeral public key is invalid")
	}
	return nil
}

func authenticateHello(secret string, value frame, protocolVersion string) ([]byte, error) {
	if err := validateHello(value, protocolVersion); err != nil {
		return nil, err
	}
	publicKey, err := hex.DecodeString(value.IdentityPublicKey)
	if err != nil {
		return nil, fmt.Errorf("decode peer identity public key: %w", err)
	}
	expectedProof, err := membershipProof(secret, value)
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

func readHandshakeFrame(reader *bufio.Reader) (frame, error) {
	line := make([]byte, 0, 4096)
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) > maxHandshakeFrameSize {
			return frame{}, errors.New("hello frame exceeds the maximum size")
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return frame{}, err
		}
		var value frame
		if err := json.Unmarshal(bytes.TrimSpace(line), &value); err != nil {
			return frame{}, fmt.Errorf("decode hello frame: %w", err)
		}
		return value, nil
	}
}

func (m *Manager) newHello(challenge string, ephemeral *ecdh.PrivateKey, secret string) (frame, *ecdh.PrivateKey, error) {
	if ephemeral == nil {
		var err error
		ephemeral, err = ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return frame{}, nil, fmt.Errorf("generate ephemeral key: %w", err)
		}
	}
	nonceBytes := make([]byte, 16)
	if _, err := rand.Read(nonceBytes); err != nil {
		return frame{}, nil, fmt.Errorf("generate handshake nonce: %w", err)
	}
	m.mu.RLock()
	local := m.localIdentity
	m.mu.RUnlock()
	host, err := m.advertisedHost()
	if err != nil {
		return frame{}, nil, fmt.Errorf("resolve LAN advertised host: %w", err)
	}
	port, err := m.peerPort()
	if err != nil {
		return frame{}, nil, err
	}
	value := frame{Magic: "RelayA", Version: m.config.ProtocolVersion, Type: "hello", HubID: m.config.HubID, Host: host, Port: port, AppVersion: m.config.AppVersion, Nonce: hex.EncodeToString(nonceBytes), Challenge: challenge, IdentityPublicKey: hex.EncodeToString(local.PublicKey), EphemeralPublicKey: hex.EncodeToString(ephemeral.PublicKey().Bytes()), SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
	value.MembershipProof, err = membershipProof(secret, value)
	if err != nil {
		return frame{}, nil, err
	}
	value.Signature, err = identitySignature(local.PrivateKey, value)
	if err != nil {
		return frame{}, nil, err
	}
	return value, ephemeral, nil
}

func (m *Manager) authenticateAndTrust(ctx context.Context, secret string, value frame) ([]byte, error) {
	publicKey, err := authenticateHello(secret, value, m.config.ProtocolVersion)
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

func deriveSessionKey(secret string, shared []byte, initiator, responder, confirmation frame) ([]byte, error) {
	secretBytes, err := networkSecretBytes(secret)
	if err != nil {
		return nil, err
	}
	transcript := bytes.NewBufferString("relaya-session-v2\x00")
	for _, value := range []frame{initiator, responder, confirmation} {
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

func parseEphemeralPublicKey(value frame) (*ecdh.PublicKey, error) {
	encoded, err := hex.DecodeString(value.EphemeralPublicKey)
	if err != nil {
		return nil, fmt.Errorf("decode peer ephemeral public key: %w", err)
	}
	return ecdh.X25519().NewPublicKey(encoded)
}

func sameHelloIdentity(left, right frame) bool {
	return left.HubID == right.HubID && left.IdentityPublicKey == right.IdentityPublicKey && left.EphemeralPublicKey == right.EphemeralPublicKey
}

func validHello(key string, value frame, protocolVersion string) bool {
	_, err := authenticateHello(key, value, protocolVersion)
	return err == nil
}
