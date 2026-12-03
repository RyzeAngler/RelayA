package lan_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/profile"
	"github.com/suxuan/suxuan/src/backend/platform/lan"
)

type gatedPeerStore struct {
	*handshakePeerStore
	entered chan struct{}
	release <-chan struct{}
	written atomic.Bool
	failure error
	once    sync.Once
}

func (s *gatedPeerStore) MarkDiscoveredPeerOffline(ctx context.Context, _ string) error {
	s.once.Do(func() { close(s.entered) })
	<-s.release
	if ctx.Err() != nil {
		return errors.New("offline write inherited cancelled session context")
	}
	s.written.Store(true)
	return s.failure
}

type gatedSnapshot struct {
	entered chan struct{}
	release <-chan struct{}
	failure error
}

func (s gatedSnapshot) LocalPeerSnapshot(context.Context) (profile.PeerSnapshot, error) {
	close(s.entered)
	<-s.release
	return profile.PeerSnapshot{}, s.failure
}
func shutdownManager(t *testing.T, hub string, peers lan.PeerStore, snapshot lan.SnapshotProvider) *lan.Manager {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	store := &handshakeKeyStore{identity: identity.KeyPair{PrivateKey: private, PublicKey: public}, trusted: map[string][]byte{}}
	if snapshot == nil {
		snapshot = handshakeSnapshotProvider{snapshot: profile.PeerSnapshot{HubID: identity.HubID(hub), Person: profile.PeerPerson{ID: identity.NewPersonID()}, Device: profile.PeerDevice{ID: identity.NewDeviceID()}}}
	}
	manager, err := lan.New(lan.Config{HubID: hub, KeyStore: store, Peers: peers, Snapshot: snapshot, ProtocolVersion: "1", AdvertiseHost: "10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	manager.ConfigureRuntime(strings.Repeat("ab", 32), 1, store.identity, "10.0.0.1:39192")
	return manager
}
func TestLANShutdownDeadlineJoinsOfflineWritesAndSnapshotChildrenAndPreservesErrors(t *testing.T) {
	offlineRelease, snapshotRelease := make(chan struct{}), make(chan struct{})
	var offlineOnce, snapshotOnce sync.Once
	offlineErr, snapshotErr := errors.New("offline store failure"), errors.New("snapshot store failure")
	peersA := &gatedPeerStore{handshakePeerStore: &handshakePeerStore{snapshots: make(chan profile.PeerSnapshot, 1)}, entered: make(chan struct{}), release: offlineRelease, failure: offlineErr}
	provider := gatedSnapshot{entered: make(chan struct{}), release: snapshotRelease, failure: snapshotErr}
	peersB := &handshakePeerStore{snapshots: make(chan profile.PeerSnapshot, 1)}
	a, b := shutdownManager(t, "hub-a", peersA, provider), shutdownManager(t, "hub-b", peersB, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		offlineOnce.Do(func() { close(offlineRelease) })
		snapshotOnce.Do(func() { close(snapshotRelease) })
		if err := a.Shutdown(context.Background()); err != nil && !errors.Is(err, offlineErr) && !errors.Is(err, snapshotErr) {
			t.Error(err)
		}
		if err := b.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	left, right := net.Pipe()
	done := make(chan struct{}, 2)
	go func() {
		a.ServeSession(ctx, left, true, &lan.Beacon{HubID: "hub-b", Host: "10.0.0.2", Port: 39192})
		done <- struct{}{}
	}()
	go func() { b.ServeSession(ctx, right, false, nil); done <- struct{}{} }()
	select {
	case <-provider.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("snapshot child did not start")
	}
	select {
	case <-peersA.snapshots:
	case <-time.After(2 * time.Second):
		t.Fatal("peer snapshot not received")
	}
	cancel()
	select {
	case <-peersA.entered:
	case <-time.After(time.Second):
		t.Fatal("offline persistence not entered")
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer stop()
	closed := make(chan error, 1)
	go func() { closed <- a.Shutdown(shutdownCtx) }()
	<-shutdownCtx.Done()
	select {
	case err := <-closed:
		t.Fatalf("shutdown returned before offline store joined: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	offlineOnce.Do(func() { close(offlineRelease) })
	select {
	case err := <-closed:
		t.Fatalf("shutdown returned before snapshot child joined: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	snapshotOnce.Do(func() { close(snapshotRelease) })
	err := <-closed
	if !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, offlineErr) || !errors.Is(err, snapshotErr) {
		t.Fatalf("joined shutdown lost deadline/repository errors: %v", err)
	}
	if !peersA.written.Load() || a.ActiveSessionCount() != 0 {
		t.Fatal("shutdown did not join actual offline write/session")
	}
	for range 2 {
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("session still running after shutdown")
		}
	}
}

type enteredConn struct {
	net.Conn
	entered chan struct{}
	once    sync.Once
}

func (c *enteredConn) SetDeadline(deadline time.Time) error {
	c.once.Do(func() { close(c.entered) })
	return c.Conn.SetDeadline(deadline)
}
func TestLANShutdownClosesAndJoinsUnauthenticatedHandshake(t *testing.T) {
	manager := shutdownManager(t, "hub-a", &handshakePeerStore{snapshots: make(chan profile.PeerSnapshot, 1)}, nil)
	left, right := net.Pipe()
	defer right.Close()
	conn := &enteredConn{Conn: left, entered: make(chan struct{})}
	done := make(chan struct{})
	go func() { manager.ServeSession(t.Context(), conn, false, nil); close(done) }()
	<-conn.entered
	if err := manager.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unauthed handshake survived shutdown")
	}
}
func TestLANShutdownAdmissionAndConcurrentWaitCannotRace(t *testing.T) {
	manager, err := lan.New(lan.Config{HubID: "racing"})
	if err != nil {
		t.Fatal(err)
	}
	var callers sync.WaitGroup
	for range 100 {
		left, right := net.Pipe()
		callers.Add(1)
		go func() {
			defer callers.Done()
			defer right.Close()
			manager.ServeSession(context.Background(), left, false, nil)
		}()
	}
	for range 4 {
		callers.Add(1)
		go func() {
			defer callers.Done()
			if err := manager.Shutdown(context.Background()); err != nil {
				t.Error(err)
			}
		}()
	}
	callers.Wait()
	if err := manager.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type startupKeyStore struct {
	*handshakeKeyStore
	entered chan struct{}
	release <-chan struct{}
	failure error
}

type cancellingSnapshot struct {
	entered chan struct{}
	failure error
}

func (s cancellingSnapshot) LocalPeerSnapshot(ctx context.Context) (profile.PeerSnapshot, error) {
	close(s.entered)
	<-ctx.Done()
	return profile.PeerSnapshot{}, errors.Join(ctx.Err(), s.failure)
}

type cancellingRevision struct {
	*handshakeKeyStore
	entered chan struct{}
	failure error
}

func (s cancellingRevision) NextSnapshotRevision(ctx context.Context, _ identity.HubID) (uint64, error) {
	close(s.entered)
	<-ctx.Done()
	return 0, errors.Join(ctx.Err(), s.failure)
}
func TestLANShutdownIgnoresOwnSnapshotCancellationButPreservesMixedRepositoryErrors(t *testing.T) {
	for _, stage := range []string{"snapshot", "revision"} {
		for _, mixed := range []bool{false, true} {
			t.Run(stage+map[bool]string{false: "/pure-cancel", true: "/mixed-failure"}[mixed], func(t *testing.T) {
				entered := make(chan struct{})
				var failure error
				if mixed {
					failure = errors.New("independent repository failure")
				}
				public, private, err := ed25519.GenerateKey(rand.Reader)
				if err != nil {
					t.Fatal(err)
				}
				keys := &handshakeKeyStore{identity: identity.KeyPair{PublicKey: public, PrivateKey: private}, trusted: map[string][]byte{}}
				var keyStore lan.KeyStore = keys
				var snapshot lan.SnapshotProvider = handshakeSnapshotProvider{}
				if stage == "snapshot" {
					snapshot = cancellingSnapshot{entered: entered, failure: failure}
				} else {
					keyStore = cancellingRevision{handshakeKeyStore: keys, entered: entered, failure: failure}
				}
				peersA := &handshakePeerStore{snapshots: make(chan profile.PeerSnapshot, 1)}
				a, err := lan.New(lan.Config{HubID: "hub-a", KeyStore: keyStore, Peers: peersA, Snapshot: snapshot, AdvertiseHost: "10.0.0.1"})
				if err != nil {
					t.Fatal(err)
				}
				a.ConfigureRuntime(strings.Repeat("ab", 32), 1, keys.identity, "10.0.0.1:39192")
				b := shutdownManager(t, "hub-b", &handshakePeerStore{snapshots: make(chan profile.PeerSnapshot, 1)}, nil)
				ctx, cancel := context.WithCancel(t.Context())
				left, right := net.Pipe()
				go a.ServeSession(ctx, left, true, &lan.Beacon{HubID: "hub-b", Host: "10.0.0.2", Port: 39192})
				go b.ServeSession(ctx, right, false, nil)
				select {
				case <-entered:
				case <-time.After(2 * time.Second):
					cancel()
					t.Fatal("snapshot worker did not enter")
				}
				cancel()
				err = a.Shutdown(context.Background())
				if mixed {
					if !errors.Is(err, failure) {
						t.Fatalf("mixed repository error hidden: %v", err)
					}
				} else if err != nil {
					t.Fatalf("clean cancellation reported as fatal: %v", err)
				}
				if err := b.Shutdown(context.Background()); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func (s startupKeyStore) ConnectionKey(context.Context) (string, uint64, error) {
	close(s.entered)
	<-s.release
	return "", 0, s.failure
}
func TestLANShutdownJoinsPartiallyConstructedStartFailure(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	failure := errors.New("key repository unavailable")
	store := startupKeyStore{handshakeKeyStore: &handshakeKeyStore{}, entered: make(chan struct{}), release: release, failure: failure}
	manager, err := lan.New(lan.Config{HubID: "starting", KeyStore: store,
		Peers: &handshakePeerStore{}, Snapshot: handshakeSnapshotProvider{}})
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan error, 1)
	go func() { started <- manager.Start(context.Background()) }()
	<-store.entered
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- manager.Shutdown(ctx) }()
	<-ctx.Done()
	select {
	case err := <-done:
		t.Fatalf("startup query still owned the repository: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	once.Do(func() { close(release) })
	if err := <-started; !errors.Is(err, failure) {
		t.Fatalf("startup repository failure lost: %v", err)
	}
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline lost after startup joined: %v", err)
	}
}
