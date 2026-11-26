package lan

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/wire"
	"github.com/relaya/relaya/src/backend/pkg/hubprotocol"
)

// ServeSession runs the handshake and authenticated session loop over conn.
func (m *Manager) ServeSession(ctx context.Context, conn net.Conn, outbound bool, remote *Beacon) {
	defer conn.Close()
	if outbound && remote != nil {
		defer func() {
			m.mu.Lock()
			delete(m.dialing, remote.HubID)
			m.mu.Unlock()
		}()
	}
	m.mu.RLock()
	key, localIdentity := m.key, m.localIdentity
	m.mu.RUnlock()
	if key == "" || validateIdentity(localIdentity) != nil {
		return
	}
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	reader := bufio.NewReader(conn)
	encoder := json.NewEncoder(conn)
	hs, err := m.performHandshake(ctx, conn, reader, encoder, outbound, remote, key, localIdentity)
	if err != nil {
		return
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return
	}
	m.runAuthenticatedSession(ctx, conn, reader, hs)
}

func (m *Manager) runAuthenticatedSession(ctx context.Context, conn net.Conn, reader *bufio.Reader, hs *handshakeResult) {
	peerHubID := hs.peerHello.HubID
	view := PeerView{
		HubID:           peerHubID,
		Address:         hs.peerHost,
		Port:            hs.peerPort,
		Status:          "offline",
		NetworkStatus:   "disconnected",
		ConnectionState: StateHandshaking,
		AppVersion:      hs.peerAppVersion,
		ProtocolVersion: hs.peerHello.Version,
		LastSeenAt:      new(time.Now().UTC()),
	}
	session := &peerSession{conn: conn, secure: hs.secure}
	m.mu.Lock()
	if old := m.sessions[peerHubID]; old != nil && old.conn != conn {
		_ = old.conn.Close()
	}
	m.sessions[peerHubID] = session
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if m.sessions[peerHubID] == session {
			delete(m.sessions, peerHubID)
		}
		m.mu.Unlock()
	}()

	snapshotDone := make(chan error, 1)
	go func() {
		snapshotDone <- m.sendPeerSnapshot(ctx, hs.secure, identity.HubID(peerHubID))
	}()

	localSnapshotSent := false
	peerSnapshotApplied := false
	heartbeatsStarted := false
	finishAuthentication := func() {
		if !localSnapshotSent || !peerSnapshotApplied || heartbeatsStarted {
			return
		}
		view.Status = "online"
		view.NetworkStatus = "connected"
		view.ConnectionState = StateAuthenticated
		m.setPeerView(view)
		go m.writeHeartbeats(ctx, hs.secure)
		heartbeatsStarted = true
	}

	for {
		select {
		case snapshotErr := <-snapshotDone:
			if snapshotErr != nil {
				m.markOfflineAndReport(ctx, peerHubID)
				return
			}
			localSnapshotSent = true
			finishAuthentication()
		default:
		}
		if err := conn.SetReadDeadline(time.Now().Add(peerTimeout)); err != nil {
			return
		}
		message, err := hs.secure.Read(reader)
		if err != nil {
			m.markOfflineAndReport(ctx, peerHubID)
			return
		}
		if message.Type == "heartbeat" && message.HubID == peerHubID {
			if view.ConnectionState != StateAuthenticated || message.Magic != "RelayA" || message.Version != m.config.ProtocolVersion {
				return
			}
			view.LastSeenAt = new(time.Now().UTC())
			if err := m.upsertPeer(ctx, view); err != nil {
				m.reportError(err)
				return
			}
			continue
		}
		if message.Magic != "RelayA" || message.Version != m.config.ProtocolVersion || message.Type != "envelope" || message.HubID != peerHubID || len(message.Payload) == 0 {
			return
		}
		var envelope wire.Envelope
		if err := json.Unmarshal(message.Payload, &envelope); err != nil || envelope.Version != hubprotocol.Version || envelope.FromHubID != identity.HubID(peerHubID) || envelope.ToHubID != identity.HubID(m.config.HubID) {
			return
		}
		if envelope.Type == string(hubprotocol.MessagePeerSnapshot) {
			updatedView, ok := m.handlePeerSnapshotFrame(ctx, hs, view, envelope)
			if !ok {
				return
			}
			view = updatedView
			peerSnapshotApplied = true
			finishAuthentication()
			continue
		}
		if view.ConnectionState != StateAuthenticated {
			return
		}
		select {
		case m.messages <- envelope:
		case <-ctx.Done():
			return
		}
	}
}

func (m *Manager) handlePeerSnapshotFrame(ctx context.Context, hs *handshakeResult, view PeerView, envelope wire.Envelope) (PeerView, bool) {
	peerHubID := hs.peerHello.HubID
	var snapshot profile.PeerSnapshot
	if err := json.Unmarshal(envelope.Payload, &snapshot); err != nil || snapshot.HubID != identity.HubID(peerHubID) || snapshot.SnapshotRevision == 0 || envelope.AggregateRevision != snapshot.SnapshotRevision {
		m.markOfflineAndReport(ctx, peerHubID)
		return view, false
	}
	authenticatedView := view
	authenticatedView.PersonID = string(snapshot.Person.ID)
	authenticatedView.DeviceID = string(snapshot.Device.ID)
	authenticatedView.DisplayName = snapshot.Person.DisplayName
	authenticatedView.DeviceName = snapshot.Device.Name
	applied, err := m.config.Peers.ApplyPeerSnapshot(ctx, snapshot, authenticatedView)
	if err != nil {
		m.reportError(fmt.Errorf("persist peer snapshot for %s: %w", peerHubID, err))
		m.markOfflineAndReport(ctx, peerHubID)
		return view, false
	}
	if !applied {
		m.mu.RLock()
		current, exists := m.peers[peerHubID]
		m.mu.RUnlock()
		if exists && current.view.ConnectionState == StateAuthenticated {
			authenticatedView = current.view
			authenticatedView.Address = hs.peerHost
			authenticatedView.Port = hs.peerPort
			authenticatedView.AppVersion = hs.peerAppVersion
			authenticatedView.ProtocolVersion = hs.peerHello.Version
			authenticatedView.LastSeenAt = new(time.Now().UTC())
		}
	}
	return authenticatedView, true
}

func (m *Manager) sendPeerSnapshot(ctx context.Context, secure *SecureCodec, peerHubID identity.HubID) error {
	snapshot, err := m.config.Snapshot.LocalPeerSnapshot(ctx)
	if err != nil {
		return fmt.Errorf("build local peer snapshot: %w", err)
	}
	revision, err := m.config.KeyStore.NextSnapshotRevision(ctx, identity.HubID(m.config.HubID))
	if err != nil {
		return fmt.Errorf("advance local peer snapshot revision: %w", err)
	}
	snapshot.SnapshotRevision = revision
	snapshot.HubID = identity.HubID(m.config.HubID)
	if snapshot.GeneratedAt.IsZero() {
		snapshot.GeneratedAt = time.Now().UTC()
	}
	envelope, err := hubprotocol.NewEnvelope(identity.HubID(m.config.HubID), peerHubID, hubprotocol.MessagePeerSnapshot, m.config.HubID, "", snapshot.SnapshotRevision, snapshot, snapshot.GeneratedAt)
	if err != nil {
		return fmt.Errorf("encode peer snapshot: %w", err)
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("marshal peer snapshot envelope: %w", err)
	}
	if err := secure.Write(Frame{Magic: "RelayA", Version: m.config.ProtocolVersion, Type: "envelope", HubID: m.config.HubID, SentAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload}); err != nil {
		return fmt.Errorf("send peer snapshot: %w", err)
	}
	return nil
}

// Messages returns authenticated Hub envelopes received from peer sessions.
func (m *Manager) Messages() <-chan wire.Envelope { return m.messages }

// Send writes one versioned Hub envelope to the authenticated session for the
// target Hub. The secure codec serializes writes with heartbeat traffic.
func (m *Manager) Send(ctx context.Context, hubID identity.HubID, envelope wire.Envelope) error {
	if envelope.ToHubID == "" {
		envelope.ToHubID = hubID
	}
	if envelope.ToHubID != hubID {
		return fmt.Errorf("wire envelope target %s does not match peer %s", envelope.ToHubID, hubID)
	}
	if envelope.FromHubID == "" {
		envelope.FromHubID = identity.HubID(m.config.HubID)
	}
	if envelope.Version == "" {
		envelope.Version = hubprotocol.Version
	}
	if envelope.Version != hubprotocol.Version {
		return fmt.Errorf("unsupported wire envelope version %q", envelope.Version)
	}
	if envelope.ID == "" || envelope.Type == "" {
		return errors.New("wire envelope id and type are required")
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	m.mu.RLock()
	session := m.sessions[string(hubID)]
	m.mu.RUnlock()
	if session == nil {
		return fmt.Errorf("peer Hub %s is not connected", hubID)
	}
	payload, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("encode wire envelope: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := session.conn.SetWriteDeadline(deadline); err != nil {
			return fmt.Errorf("set peer write deadline: %w", err)
		}
		defer func() { _ = session.conn.SetWriteDeadline(time.Time{}) }()
	}
	return session.secure.Write(Frame{Magic: "RelayA", Version: m.config.ProtocolVersion, Type: "envelope", HubID: m.config.HubID, SentAt: time.Now().UTC().Format(time.RFC3339Nano), Payload: payload})
}

func (m *Manager) writeHeartbeats(ctx context.Context, secure *SecureCodec) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			message := Frame{Magic: "RelayA", Version: m.config.ProtocolVersion, Type: "heartbeat", HubID: m.config.HubID, SentAt: time.Now().UTC().Format(time.RFC3339Nano)}
			if err := secure.Write(message); err != nil {
				return
			}
		}
	}
}
