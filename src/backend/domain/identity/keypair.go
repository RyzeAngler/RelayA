package identity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
)

// KeyPair is the persistent Ed25519 installation identity used by an
// authenticated RelayA Hub session.
type KeyPair struct {
	PrivateKey []byte
	PublicKey  []byte
}

// GenerateKeyPair creates a new Ed25519 installation identity key pair.
func GenerateKeyPair() (KeyPair, error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return KeyPair{}, fmt.Errorf("generate installation identity: %w", err)
	}
	return KeyPair{
		PrivateKey: append([]byte(nil), privateKey...),
		PublicKey:  append([]byte(nil), publicKey...),
	}, nil
}

// ValidateKeyPair verifies that an Ed25519 private/public key pair is well-formed and matched.
func ValidateKeyPair(value KeyPair) error {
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

// ValidatePublicKey verifies that a raw Ed25519 public key has the expected byte length.
func ValidatePublicKey(publicKey []byte) error {
	if len(publicKey) != ed25519.PublicKeySize {
		return errors.New("peer identity public key has invalid length")
	}
	return nil
}
