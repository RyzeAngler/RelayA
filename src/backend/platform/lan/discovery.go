package lan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"
)

func (m *Manager) discoveryLoop(ctx context.Context, conn *net.UDPConn) {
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
		var value Beacon
		if json.Unmarshal(buffer[:n], &value) != nil || value.Magic != "Suxuan" || value.Version != m.config.ProtocolVersion || value.HubID == m.config.HubID || value.InstanceNonce == "" {
			continue
		}
		m.mu.RLock()
		started := m.started && !m.closing
		m.mu.RUnlock()
		if !started || value.Host == "" || value.Port < 1 {
			continue
		}
		seen, err := time.Parse(time.RFC3339Nano, value.SentAt)
		if err != nil || time.Since(seen) > discoveryWindow || time.Until(seen) > discoveryWindow {
			continue
		}
		latency := max(0, int(time.Since(seen).Milliseconds()))
		m.setPeerView(PeerView{
			HubID:           value.HubID,
			Address:         value.Host,
			Port:            value.Port,
			Status:          "offline",
			NetworkStatus:   "disconnected",
			ConnectionState: StateDiscovered,
			LatencyMS:       latency,
			AppVersion:      value.AppVersion,
			ProtocolVersion: value.Version,
			LastSeenAt:      new(time.Now().UTC()),
		})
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
	key, udp, addr := m.key, m.udp, m.listenAddr
	m.mu.RUnlock()
	if key == "" || udp == nil {
		return nil
	}
	peerPort, err := splitListenerPort(addr)
	if err != nil {
		return err
	}
	host, err := m.advertisedHost()
	if err != nil {
		return fmt.Errorf("resolve LAN advertised host: %w", err)
	}
	value, err := json.Marshal(Beacon{
		Magic:         "Suxuan",
		Version:       m.config.ProtocolVersion,
		HubID:         m.config.HubID,
		InstanceNonce: m.instanceNonce,
		Host:          host,
		Port:          peerPort,
		AppVersion:    m.config.AppVersion,
		SentAt:        time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return fmt.Errorf("encode LAN discovery beacon: %w", err)
	}
	if _, err := udp.WriteToUDP(value, &net.UDPAddr{IP: net.ParseIP(m.config.DiscoveryGroup), Port: m.config.DiscoveryPort}); err != nil {
		return fmt.Errorf("send LAN discovery beacon: %w", err)
	}
	return nil
}

func (m *Manager) ensureSession(ctx context.Context, value Beacon) {
	// Only the lexicographically smaller HubID dials. This deterministic rule
	// prevents both peers from opening competing TCP sessions at once.
	if m.config.HubID >= value.HubID {
		return
	}
	m.mu.RLock()
	_, exists := m.sessions[value.HubID]
	_, pending := m.dialing[value.HubID]
	dialKey := m.key
	m.mu.RUnlock()
	if exists || pending {
		return
	}
	m.mu.Lock()
	if _, exists := m.sessions[value.HubID]; exists || m.closing {
		m.mu.Unlock()
		return
	}
	if _, pending := m.dialing[value.HubID]; pending {
		m.mu.Unlock()
		return
	}
	m.dialing[value.HubID] = struct{}{}
	m.mu.Unlock()
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(value.Host, strconv.Itoa(value.Port)))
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
		m.closeResource(conn)
		m.mu.Lock()
		delete(m.dialing, value.HubID)
		m.mu.Unlock()
		return
	}
	m.startSession(ctx, conn, true, &value)
}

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
	address := m.listenAddr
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
