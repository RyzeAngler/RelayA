package lan_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/platform/lan"
)

type memoryConn struct{ bytes.Buffer }

func (memoryConn) Close() error                     { return nil }
func (memoryConn) LocalAddr() net.Addr              { return memoryAddr("local") }
func (memoryConn) RemoteAddr() net.Addr             { return memoryAddr("remote") }
func (memoryConn) SetDeadline(time.Time) error      { return nil }
func (memoryConn) SetReadDeadline(time.Time) error  { return nil }
func (memoryConn) SetWriteDeadline(time.Time) error { return nil }

type memoryAddr string

func (a memoryAddr) Network() string { return "memory" }
func (a memoryAddr) String() string  { return string(a) }

func TestSecureCodecRejectsReplay(t *testing.T) {
	key := bytes.Repeat([]byte{0x2a}, 32)
	wireData := &memoryConn{}
	writer, err := lan.NewSecureCodec(key, "hub-a", "hub-b", "1", wireData)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	if err := writer.Write(lan.Frame{Magic: "RelayA", Version: "1", Type: "heartbeat", HubID: "hub-a", SentAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatalf("write frame: %v", err)
	}
	reader, err := lan.NewSecureCodec(key, "hub-b", "hub-a", "1", &memoryConn{})
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	stream := bytes.NewReader(wireData.Bytes())
	if _, err := reader.Read(stream); err != nil {
		t.Fatalf("read first frame: %v", err)
	}
	if _, err := reader.Read(bytes.NewReader(wireData.Bytes())); err == nil {
		t.Fatal("replayed secure frame was accepted")
	}
}

func TestSecureCodecRejectsSequenceSkip(t *testing.T) {
	key := bytes.Repeat([]byte{0x3b}, 32)
	wireData := &memoryConn{}
	writer, err := lan.NewSecureCodec(key, "hub-a", "hub-b", "1", wireData)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	for _, kind := range []string{"heartbeat", "heartbeat"} {
		if err := writer.Write(lan.Frame{Magic: "RelayA", Version: "1", Type: kind, HubID: "hub-a", SentAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
			t.Fatalf("write frame: %v", err)
		}
	}
	stream := rewriteSecurePackets(t, wireData.Bytes(), func(index int, packet *lan.SecurePacket) {
		if index == 1 {
			packet.Sequence = 3
		}
	})
	reader, err := lan.NewSecureCodec(key, "hub-b", "hub-a", "1", &memoryConn{})
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	if _, err := reader.Read(bytes.NewReader(stream)); err != nil {
		t.Fatalf("read first frame: %v", err)
	}
	if _, err := reader.Read(bytes.NewReader(stream[packetOffset(t, stream, 1):])); err == nil {
		t.Fatal("sequence-skipped secure frame was accepted")
	}
}

func TestSecureCodecRejectsCiphertextTampering(t *testing.T) {
	key := bytes.Repeat([]byte{0x4c}, 32)
	wireData := &memoryConn{}
	writer, err := lan.NewSecureCodec(key, "hub-a", "hub-b", "1", wireData)
	if err != nil {
		t.Fatalf("new writer: %v", err)
	}
	if err := writer.Write(lan.Frame{Magic: "RelayA", Version: "1", Type: "heartbeat", HubID: "hub-a", SentAt: time.Now().UTC().Format(time.RFC3339Nano)}); err != nil {
		t.Fatalf("write frame: %v", err)
	}
	stream := rewriteSecurePackets(t, wireData.Bytes(), func(_ int, packet *lan.SecurePacket) {
		packet.Ciphertext[0] ^= 0xff
	})
	reader, err := lan.NewSecureCodec(key, "hub-b", "hub-a", "1", &memoryConn{})
	if err != nil {
		t.Fatalf("new reader: %v", err)
	}
	if _, err := reader.Read(bytes.NewReader(stream)); err == nil {
		t.Fatal("tampered secure frame was accepted")
	}
}

func rewriteSecurePackets(t *testing.T, data []byte, mutate func(int, *lan.SecurePacket)) []byte {
	t.Helper()
	var output bytes.Buffer
	reader := bytes.NewReader(data)
	index := 0
	for reader.Len() > 0 {
		var size [4]byte
		if _, err := io.ReadFull(reader, size[:]); err != nil {
			t.Fatalf("read packet size: %v", err)
		}
		packetBytes := make([]byte, binary.BigEndian.Uint32(size[:]))
		if _, err := io.ReadFull(reader, packetBytes); err != nil {
			t.Fatalf("read packet: %v", err)
		}
		var packet lan.SecurePacket
		if err := json.Unmarshal(packetBytes, &packet); err != nil {
			t.Fatalf("decode packet: %v", err)
		}
		mutate(index, &packet)
		packetBytes, err := json.Marshal(packet)
		if err != nil {
			t.Fatalf("encode packet: %v", err)
		}
		binary.BigEndian.PutUint32(size[:], uint32(len(packetBytes)))
		if _, err := output.Write(size[:]); err != nil {
			t.Fatalf("write packet size: %v", err)
		}
		if _, err := output.Write(packetBytes); err != nil {
			t.Fatalf("write packet: %v", err)
		}
		index++
	}
	return output.Bytes()
}

func packetOffset(t *testing.T, data []byte, target int) int {
	t.Helper()
	reader := bytes.NewReader(data)
	offset := 0
	for index := 0; index < target; index++ {
		var size [4]byte
		if _, err := io.ReadFull(reader, size[:]); err != nil {
			t.Fatalf("read packet size: %v", err)
		}
		length := int(binary.BigEndian.Uint32(size[:]))
		if length < 1 || length > reader.Len() {
			t.Fatalf("invalid test packet length %d", length)
		}
		if _, err := reader.Seek(int64(length), io.SeekCurrent); err != nil {
			t.Fatalf("seek packet: %v", err)
		}
		offset += 4 + length
	}
	return offset
}
