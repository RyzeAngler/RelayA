package identity

// KeyPair is the persistent installation identity used by an authenticated
// RelayA Hub session. The concrete cryptographic algorithm is owned by the
// transport layer; these byte slices are only the persisted key material.
type KeyPair struct {
	PrivateKey []byte
	PublicKey  []byte
}
