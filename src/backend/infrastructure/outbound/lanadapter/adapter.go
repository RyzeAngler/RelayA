// Package lanadapter bridges platform/lan and application/sqlite ports so
// platform/lan remains independent of application DTOs and persistence.
package lanadapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/platform/lan"
)

// ConnectionManager adapts *lan.Manager to application.ConnectionManager.
type ConnectionManager struct {
	manager *lan.Manager
}

// NewConnectionManager wraps manager as an application.ConnectionManager.
func NewConnectionManager(manager *lan.Manager) ConnectionManager {
	return ConnectionManager{manager: manager}
}

func (a ConnectionManager) Connection(ctx context.Context) (application.ConnectionView, error) {
	info, err := a.manager.Connection(ctx)
	if err != nil {
		return application.ConnectionView{}, mapLANError(err)
	}
	return toApplicationConnectionView(info), nil
}

func (a ConnectionManager) UpdateKey(ctx context.Context, key string) (application.ConnectionView, error) {
	info, err := a.manager.UpdateKey(ctx, key)
	if err != nil {
		return application.ConnectionView{}, mapLANError(err)
	}
	return toApplicationConnectionView(info), nil
}

func (a ConnectionManager) ClearKey(ctx context.Context) (application.ConnectionView, error) {
	info, err := a.manager.ClearKey(ctx)
	if err != nil {
		return application.ConnectionView{}, mapLANError(err)
	}
	return toApplicationConnectionView(info), nil
}

func mapLANError(err error) error {
	if errors.Is(err, lan.ErrInvalidKey) {
		return fmt.Errorf("%w: %v", application.ErrInvalidArgument, err)
	}
	return err
}

func toApplicationConnectionView(info lan.ConnectionInfo) application.ConnectionView {
	peers := make([]application.ConnectionPeerView, 0, len(info.Peers))
	for _, peer := range info.Peers {
		peers = append(peers, toApplicationPeerView(peer))
	}
	return application.ConnectionView{
		Enabled:           info.Enabled,
		KeyConfigured:     info.KeyConfigured,
		KeyFingerprint:    info.KeyFingerprint,
		DiscoveryAddress:  info.DiscoveryAddress,
		PeerListenAddress: info.PeerListenAddress,
		Revision:          info.Revision,
		Peers:             peers,
	}
}

func toApplicationPeerView(peer lan.PeerView) application.ConnectionPeerView {
	return application.ConnectionPeerView{
		HubID:           peer.HubID,
		PersonID:        peer.PersonID,
		DeviceID:        peer.DeviceID,
		DisplayName:     peer.DisplayName,
		DeviceName:      peer.DeviceName,
		Address:         peer.Address,
		Port:            peer.Port,
		Status:          peer.Status,
		NetworkStatus:   peer.NetworkStatus,
		ConnectionState: string(peer.ConnectionState),
		LatencyMS:       peer.LatencyMS,
		AppVersion:      peer.AppVersion,
		ProtocolVersion: peer.ProtocolVersion,
		LastSeenAt:      peer.LastSeenAt,
	}
}

// ApplicationPeerStore is the persistence interface implemented by sqlite.Store.
type ApplicationPeerStore interface {
	UpsertDiscoveredPeer(context.Context, application.ConnectionPeerView) error
	ApplyPeerSnapshot(context.Context, profile.PeerSnapshot, application.ConnectionPeerView) (bool, error)
	MarkDiscoveredPeerOffline(context.Context, string) error
}

// PeerStore adapts ApplicationPeerStore to lan.PeerStore.
type PeerStore struct {
	store ApplicationPeerStore
}

// NewPeerStore wraps store as a lan.PeerStore.
func NewPeerStore(store ApplicationPeerStore) PeerStore {
	return PeerStore{store: store}
}

func (a PeerStore) UpsertDiscoveredPeer(ctx context.Context, value lan.PeerView) error {
	return a.store.UpsertDiscoveredPeer(ctx, toApplicationPeerView(value))
}

func (a PeerStore) ApplyPeerSnapshot(ctx context.Context, snapshot profile.PeerSnapshot, value lan.PeerView) (bool, error) {
	return a.store.ApplyPeerSnapshot(ctx, snapshot, toApplicationPeerView(value))
}

func (a PeerStore) MarkDiscoveredPeerOffline(ctx context.Context, hubID string) error {
	return a.store.MarkDiscoveredPeerOffline(ctx, hubID)
}

var (
	_ application.ConnectionManager = ConnectionManager{}
	_ lan.PeerStore                 = PeerStore{}
)
