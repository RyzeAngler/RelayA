package lan

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

const maxSecurePacketSize = 1024 * 1024

type securePacket struct {
	Sequence   uint64 `json:"sequence"`
	HubID      string `json:"hub_id"`
	Version    string `json:"version"`
	Nonce      []byte `json:"nonce"`
	Ciphertext []byte `json:"ciphertext"`
}

type secureAAD struct {
	Protocol  string `json:"protocol"`
	Direction string `json:"direction"`
	HubID     string `json:"hub_id"`
	Version   string `json:"version"`
	Sequence  uint64 `json:"sequence"`
}

// secureCodec encrypts every post-handshake frame with AES-GCM. The packet
// sequence is authenticated as header data and must advance exactly by one;
// replayed, rolled-back, or skipped packets terminate the session.
type secureCodec struct {
	conn        net.Conn
	gcm         cipher.AEAD
	localHubID  string
	remoteHubID string
	protocol    string
	mu          sync.Mutex
	sendSeq     uint64
	receiveSeq  uint64
}

func newSecureCodec(key []byte, localHubID, remoteHubID, protocol string, conn net.Conn) (*secureCodec, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create LAN cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create LAN AEAD: %w", err)
	}
	if localHubID == "" || remoteHubID == "" || protocol == "" || conn == nil {
		return nil, errors.New("LAN secure codec parameters are incomplete")
	}
	return &secureCodec{conn: conn, gcm: gcm, localHubID: localHubID, remoteHubID: remoteHubID, protocol: protocol}, nil
}

func (c *secureCodec) write(value frame) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return errors.New("LAN secure codec is not attached")
	}
	if value.HubID != c.localHubID || value.Version != c.protocol {
		return errors.New("LAN secure frame sender or protocol does not match session")
	}
	if c.sendSeq == ^uint64(0) {
		return errors.New("LAN secure send sequence exhausted")
	}
	c.sendSeq++
	value.Sequence = c.sendSeq
	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode LAN secure frame: %w", err)
	}
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("generate LAN frame nonce: %w", err)
	}
	aad, err := json.Marshal(secureAAD{Protocol: "relaya-secure-v2", Direction: c.localHubID + "->" + c.remoteHubID, HubID: c.localHubID, Version: c.protocol, Sequence: c.sendSeq})
	if err != nil {
		return fmt.Errorf("encode LAN frame authentication data: %w", err)
	}
	sealed := c.gcm.Seal(nil, nonce, payload, aad)
	packet, err := json.Marshal(securePacket{Sequence: c.sendSeq, HubID: c.localHubID, Version: c.protocol, Nonce: nonce, Ciphertext: sealed})
	if err != nil {
		return fmt.Errorf("encode LAN secure packet: %w", err)
	}
	if len(packet) > maxSecurePacketSize {
		return errors.New("LAN frame is too large")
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
	if length == 0 || length > maxSecurePacketSize {
		return frame{}, errors.New("invalid LAN encrypted frame length")
	}
	packetBytes := make([]byte, length)
	if _, err := io.ReadFull(reader, packetBytes); err != nil {
		return frame{}, err
	}
	var packet securePacket
	if err := json.Unmarshal(packetBytes, &packet); err != nil {
		return frame{}, fmt.Errorf("decode LAN secure packet: %w", err)
	}
	if packet.HubID != c.remoteHubID || packet.Version != c.protocol || packet.Sequence == 0 || packet.Sequence != c.receiveSeq+1 || len(packet.Nonce) != c.gcm.NonceSize() || len(packet.Ciphertext) == 0 {
		return frame{}, errors.New("LAN secure frame sequence or header is invalid")
	}
	aad, err := json.Marshal(secureAAD{Protocol: "relaya-secure-v2", Direction: c.remoteHubID + "->" + c.localHubID, HubID: c.remoteHubID, Version: c.protocol, Sequence: packet.Sequence})
	if err != nil {
		return frame{}, fmt.Errorf("encode LAN frame authentication data: %w", err)
	}
	plaintext, err := c.gcm.Open(nil, packet.Nonce, packet.Ciphertext, aad)
	if err != nil {
		return frame{}, errors.New("LAN encrypted frame authentication failed")
	}
	var value frame
	if err := json.Unmarshal(plaintext, &value); err != nil {
		return frame{}, fmt.Errorf("decode LAN secure frame: %w", err)
	}
	if value.Sequence != packet.Sequence || value.HubID != c.remoteHubID || value.Version != c.protocol {
		return frame{}, errors.New("LAN secure frame payload header is invalid")
	}
	c.receiveSeq = packet.Sequence
	return value, nil
}

func writeFull(writer io.Writer, value []byte) error {
	for len(value) > 0 {
		written, err := writer.Write(value)
		if err != nil {
			return err
		}
		if written <= 0 || written > len(value) {
			return io.ErrShortWrite
		}
		value = value[written:]
	}
	return nil
}
