package lan

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
)

// Start registers its construction before I/O, so concurrent shutdown also joins
// partially initialized managers. No loops are launched until all sockets exist.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.closing || m.starting || m.started {
		m.mu.Unlock()
		return errors.New("LAN manager is already started or shutting down")
	}
	m.starting = true
	m.owned.Add(1)
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.starting = false; m.mu.Unlock(); m.owned.Done() }()
	if m.config.KeyStore == nil || m.config.Peers == nil || m.config.Snapshot == nil {
		return errors.New("LAN key store, peer store and snapshot provider are required")
	}
	key, revision, err := m.config.KeyStore.ConnectionKey(ctx)
	if err != nil {
		return fmt.Errorf("load LAN connection key: %w", err)
	}
	if key != "" {
		if err := ValidateNetworkSecret(key); err != nil {
			return fmt.Errorf("load LAN connection key: %w", err)
		}
	}
	localIdentity, err := m.config.KeyStore.LocalIdentity(ctx)
	if err != nil {
		return fmt.Errorf("load LAN installation identity: %w", err)
	}
	if err := validateIdentity(localIdentity); err != nil {
		return fmt.Errorf("load LAN installation identity: %w", err)
	}
	listener, err := net.Listen("tcp", m.config.PeerAddress)
	if err != nil {
		return fmt.Errorf("listen LAN peer endpoint: %w", err)
	}
	if key != "" {
		if _, err := m.advertisedHost(); err != nil {
			m.closeResource(listener)
			return fmt.Errorf("resolve LAN advertised host: %w", err)
		}
		if _, err := splitListenerPort(listener.Addr().String()); err != nil {
			m.closeResource(listener)
			return err
		}
	}
	udp, err := net.ListenMulticastUDP("udp4", nil, &net.UDPAddr{IP: net.ParseIP(m.config.DiscoveryGroup), Port: m.config.DiscoveryPort})
	if err != nil {
		m.closeResource(listener)
		return fmt.Errorf("listen LAN discovery: %w", err)
	}
	m.mu.Lock()
	if m.closing || ctx.Err() != nil {
		m.mu.Unlock()
		m.closeResource(listener)
		m.closeResource(udp)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return context.Canceled
	}
	m.key, m.keyRevision, m.listener, m.udp, m.listenAddr, m.localIdentity, m.started = key, revision, listener, udp, listener.Addr().String(), localIdentity, true
	m.owned.Add(4)
	m.mu.Unlock()
	go func() { defer m.owned.Done(); m.acceptLoop(m.lifetime, listener) }()
	go func() { defer m.owned.Done(); m.discoveryLoop(m.lifetime, udp) }()
	go func() { defer m.owned.Done(); m.beaconLoop(m.lifetime) }()
	go func() {
		defer m.owned.Done()
		select {
		case <-ctx.Done():
			m.stopOwned()
		case <-m.lifetime.Done():
		}
	}()
	return nil
}

func (m *Manager) acceptLoop(ctx context.Context, listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() == nil {
				m.reportError(fmt.Errorf("accept LAN peer connection: %w", err))
			}
			return
		}
		m.startSession(ctx, conn, false, nil)
	}
}

func (m *Manager) beginSession(conn net.Conn) bool {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		m.closeResource(conn)
		return false
	}
	m.connections[conn] = struct{}{}
	m.owned.Add(1)
	m.mu.Unlock()
	return true
}
func (m *Manager) startSession(ctx context.Context, conn net.Conn, outbound bool, remote *Beacon) {
	if m.beginSession(conn) {
		go m.serveSession(ctx, conn, outbound, remote)
	}
}
func (m *Manager) endSession(conn net.Conn) {
	m.mu.Lock()
	delete(m.connections, conn)
	m.mu.Unlock()
	m.owned.Done()
}

func (m *Manager) closeResource(resource io.Closer) {
	if err := resource.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
		m.reportError(fmt.Errorf("close LAN resource: %w", err))
	}
}

func (m *Manager) stopOwned() {
	m.stopOnce.Do(func() {
		m.mu.Lock()
		m.closing, m.started = true, false
		resources := make([]io.Closer, 0, len(m.connections)+2)
		if m.listener != nil {
			resources = append(resources, m.listener)
		}
		if m.udp != nil {
			resources = append(resources, m.udp)
		}
		for conn := range m.connections {
			resources = append(resources, conn)
		}
		m.mu.Unlock()
		m.cancel()
		for _, resource := range resources {
			m.closeResource(resource)
		}
	})
}

// Shutdown never returns while an owned loop, session, heartbeat, snapshot or
// offline persistence callback can still access the repository. A deadline is
// retained as an error but does not replace joining these owners.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.stopOwned()
	done := make(chan struct{})
	go func() { m.owned.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		<-done
	}
	m.mu.RLock()
	failure := m.failure
	m.mu.RUnlock()
	return errors.Join(ctx.Err(), failure)
}
