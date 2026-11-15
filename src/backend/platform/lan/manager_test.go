package lan

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
)

func TestValidateNetworkSecretRequires256BitHex(t *testing.T) {
	valid := strings.Repeat("ab", 32)
	for name, value := range map[string]string{
		"empty":  "",
		"short":  strings.Repeat("a", 63),
		"nonhex": strings.Repeat("g", 64),
	} {
		t.Run(name, func(t *testing.T) {
			if err := validateNetworkSecret(value); err == nil {
				t.Fatalf("validateNetworkSecret(%q) succeeded", value)
			}
		})
	}
	if err := validateNetworkSecret(valid); err != nil {
		t.Fatalf("validateNetworkSecret(valid) = %v", err)
	}
}

func TestDeriveSessionKeyIsSymmetricAndNotRawSecretHash(t *testing.T) {
	secret := strings.Repeat("ab", 32)
	initiator := frame{Version: "1", Type: "hello", HubID: "hub-a", Host: "10.0.0.1", Port: 39192, AppVersion: "test", Nonce: "nonce-a", EphemeralPublicKey: "ephemeral-a", IdentityPublicKey: "identity-a", SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
	responder := frame{Version: "1", Type: "hello", HubID: "hub-b", Host: "10.0.0.2", Port: 39192, AppVersion: "test", Nonce: "nonce-b", Challenge: "nonce-a", EphemeralPublicKey: "ephemeral-b", IdentityPublicKey: "identity-b", SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
	confirmation := frame{Version: "1", Type: "hello", HubID: "hub-a", Host: "10.0.0.1", Port: 39192, AppVersion: "test", Nonce: "nonce-c", Challenge: "nonce-b", EphemeralPublicKey: "ephemeral-a", IdentityPublicKey: "identity-a", SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
	alice, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate alice key: %v", err)
	}
	bob, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate bob key: %v", err)
	}
	sharedAlice, err := alice.ECDH(bob.PublicKey())
	if err != nil {
		t.Fatalf("alice ECDH: %v", err)
	}
	sharedBob, err := bob.ECDH(alice.PublicKey())
	if err != nil {
		t.Fatalf("bob ECDH: %v", err)
	}
	first, err := deriveSessionKey(secret, sharedAlice, initiator, responder, confirmation)
	if err != nil {
		t.Fatalf("derive alice key: %v", err)
	}
	second, err := deriveSessionKey(secret, sharedBob, initiator, responder, confirmation)
	if err != nil {
		t.Fatalf("derive bob key: %v", err)
	}
	if string(first) != string(second) {
		t.Fatalf("session key is not symmetric: %x != %x", first, second)
	}
	digest := sha256.Sum256([]byte(secret))
	if string(first) == string(digest[:]) {
		t.Fatalf("session key is the raw network-secret hash: %x", first)
	}
	if len(first) != 32 {
		t.Fatalf("session key length = %d, want 32", len(first))
	}
}

func TestAuthenticateHelloRequiresFreshIdentityAndMembershipProof(t *testing.T) {
	key := strings.Repeat("ab", 32)
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate identity: %v", err)
	}
	ephemeral, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ephemeral key: %v", err)
	}
	now := time.Now().UTC()
	value := frame{Magic: "RelayA", Version: "1", Type: "hello", HubID: "hub-b", Host: "10.0.0.2", Port: 39192, Nonce: "nonce-b", IdentityPublicKey: hex.EncodeToString(publicKey), EphemeralPublicKey: hex.EncodeToString(ephemeral.PublicKey().Bytes()), SentAt: now.Format(time.RFC3339Nano)}
	value.MembershipProof, err = membershipProof(key, value)
	if err != nil {
		t.Fatalf("membership proof: %v", err)
	}
	value.Signature, err = identitySignature(privateKey, value)
	if err != nil {
		t.Fatalf("identity signature: %v", err)
	}
	if _, err := authenticateHello(key, value, "1"); err != nil {
		t.Fatalf("fresh authenticated hello was rejected: %v", err)
	}
	value.SentAt = now.Add(-handshakeWindow - time.Second).Format(time.RFC3339Nano)
	value.MembershipProof, err = membershipProof(key, value)
	if err != nil {
		t.Fatalf("stale membership proof: %v", err)
	}
	value.Signature, err = identitySignature(privateKey, value)
	if err != nil {
		t.Fatalf("stale identity signature: %v", err)
	}
	if _, err := authenticateHello(key, value, "1"); err == nil {
		t.Fatal("stale signed hello was accepted")
	}
}

func TestManagerReportsTheFirstBackgroundError(t *testing.T) {
	manager, err := New(Config{HubID: "hub-test"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	manager.reportError(errors.New("listener failed"))
	manager.reportError(errors.New("second error"))

	select {
	case reported := <-manager.Errors():
		if reported.Error() != "listener failed" {
			t.Fatalf("reported error = %q, want first background error", reported)
		}
	case <-time.After(time.Second):
		t.Fatal("manager did not report background error")
	}
}

type handshakeKeyStore struct {
	identity identity.KeyPair
	mu       sync.Mutex
	trusted  map[string][]byte
	rev      uint64
}

func (s *handshakeKeyStore) ConnectionKey(context.Context) (string, uint64, error) {
	return strings.Repeat("ab", 32), 1, nil
}

func (s *handshakeKeyStore) SetConnectionKey(context.Context, string) error { return nil }

func (s *handshakeKeyStore) LocalIdentity(context.Context) (identity.KeyPair, error) {
	return s.identity, nil
}

func (s *handshakeKeyStore) TrustedPeerIdentity(_ context.Context, hubID string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key, found := s.trusted[hubID]
	return append([]byte(nil), key...), found, nil
}

func (s *handshakeKeyStore) TrustPeerIdentity(_ context.Context, hubID string, publicKey []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, found := s.trusted[hubID]; found && !bytes.Equal(existing, publicKey) {
		return ErrPeerIdentityChanged
	}
	s.trusted[hubID] = append([]byte(nil), publicKey...)
	return nil
}

func (s *handshakeKeyStore) NextSnapshotRevision(context.Context, identity.HubID) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rev++
	return s.rev, nil
}

type handshakePeerStore struct{ snapshots chan profile.PeerSnapshot }

func (s *handshakePeerStore) UpsertDiscoveredPeer(context.Context, application.ConnectionPeerView) error {
	return nil
}

func (s *handshakePeerStore) ApplyPeerSnapshot(_ context.Context, snapshot profile.PeerSnapshot, _ application.ConnectionPeerView) (bool, error) {
	s.snapshots <- snapshot
	return true, nil
}

func (s *handshakePeerStore) MarkDiscoveredPeerOffline(context.Context, string) error { return nil }

type handshakeSnapshotProvider struct{ snapshot profile.PeerSnapshot }

func (s handshakeSnapshotProvider) LocalPeerSnapshot(context.Context) (profile.PeerSnapshot, error) {
	return s.snapshot, nil
}

func TestManagersCompleteAuthenticatedEncryptedHandshake(t *testing.T) {
	key := strings.Repeat("ab", 32)
	publicA, privateA, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate identity A: %v", err)
	}
	publicB, privateB, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate identity B: %v", err)
	}
	hubA, hubB := "hub-a", "hub-b"
	personA, personB := identity.NewPersonID(), identity.NewPersonID()
	deviceA, deviceB := identity.NewDeviceID(), identity.NewDeviceID()
	storeA := &handshakeKeyStore{identity: identity.KeyPair{PrivateKey: privateA, PublicKey: publicA}, trusted: make(map[string][]byte)}
	storeB := &handshakeKeyStore{identity: identity.KeyPair{PrivateKey: privateB, PublicKey: publicB}, trusted: make(map[string][]byte)}
	peersA := &handshakePeerStore{snapshots: make(chan profile.PeerSnapshot, 1)}
	peersB := &handshakePeerStore{snapshots: make(chan profile.PeerSnapshot, 1)}
	managerA, err := New(Config{KeyStore: storeA, HubID: hubA, ProtocolVersion: "1", AdvertiseHost: "10.0.0.1", Peers: peersA, Snapshot: handshakeSnapshotProvider{snapshot: profile.PeerSnapshot{HubID: identity.HubID(hubA), Person: profile.PeerPerson{ID: personA, DisplayName: "A"}, Device: profile.PeerDevice{ID: deviceA, Name: "A device"}}}})
	if err != nil {
		t.Fatalf("New manager A: %v", err)
	}
	managerB, err := New(Config{KeyStore: storeB, HubID: hubB, ProtocolVersion: "1", AdvertiseHost: "10.0.0.2", Peers: peersB, Snapshot: handshakeSnapshotProvider{snapshot: profile.PeerSnapshot{HubID: identity.HubID(hubB), Person: profile.PeerPerson{ID: personB, DisplayName: "B"}, Device: profile.PeerDevice{ID: deviceB, Name: "B device"}}}})
	if err != nil {
		t.Fatalf("New manager B: %v", err)
	}
	managerA.key, managerA.keyRev, managerA.localIdentity, managerA.addr = key, 1, storeA.identity, "10.0.0.1:39192"
	managerB.key, managerB.keyRev, managerB.localIdentity, managerB.addr = key, 1, storeB.identity, "10.0.0.2:39192"
	connectionA, connectionB := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{}, 2)
	go func() {
		managerA.handleSession(ctx, connectionA, true, &beacon{HubID: hubB, Host: "10.0.0.2", Port: 39192, Version: "1"})
		done <- struct{}{}
	}()
	go func() {
		managerB.handleSession(ctx, connectionB, false, nil)
		done <- struct{}{}
	}()
	select {
	case snapshot := <-peersA.snapshots:
		if snapshot.HubID != identity.HubID(hubB) {
			t.Fatalf("manager A received snapshot for %s, want %s", snapshot.HubID, hubB)
		}
	case <-time.After(2 * time.Second):
		select {
		case err := <-managerA.Errors():
			t.Fatalf("manager A did not receive snapshot; background error: %v", err)
		default:
		}
		select {
		case err := <-managerB.Errors():
			t.Fatalf("manager A did not receive snapshot; manager B background error: %v", err)
		default:
		}
		t.Fatalf("manager A did not receive authenticated peer snapshot; sessions A=%d B=%d", len(managerA.sess), len(managerB.sess))
	}
	select {
	case snapshot := <-peersB.snapshots:
		if snapshot.HubID != identity.HubID(hubA) {
			t.Fatalf("manager B received snapshot for %s, want %s", snapshot.HubID, hubA)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("manager B did not receive authenticated peer snapshot")
	}
	connectionA.Close()
	connectionB.Close()
	for range 2 {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("handshake session did not close")
		}
	}
}
