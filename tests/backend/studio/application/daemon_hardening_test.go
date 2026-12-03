//go:build unix

package application_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type cancelStore struct {
	*memoryServices
	afterSave context.CancelFunc
}

func (s *cancelStore) Save(ctx context.Context, v agentruntime.BackgroundService) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.memoryServices.Save(ctx, v); err != nil {
		return err
	}
	if s.afterSave != nil {
		s.afterSave()
	}
	return nil
}

type contextEvents struct{ calls int }

func (e *contextEvents) PublishBackgroundService(ctx context.Context, _ agentruntime.BackgroundService) error {
	e.calls++
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 3*time.Second {
		return errors.New("publication not bounded")
	}
	return nil
}

type handleRunner struct {
	handles []application.ManagedProcess
	next    int
}

func (r *handleRunner) Start(context.Context, agentruntime.BackgroundService) (application.ManagedProcess, error) {
	h := r.handles[r.next]
	r.next++
	return h, nil
}
func TestDaemonCallerCancellationDoesNotPoisonUnownedServiceAndPublishIsDetached(t *testing.T) {
	base := &memoryServices{rows: map[string]agentruntime.BackgroundService{}}
	store := &cancelStore{memoryServices: base}
	events := &contextEvents{}
	s, err := application.NewDaemonSupervisor(store, &handleRunner{}, noScanner{}, events, daemonClock{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store.afterSave = cancel
	row, err := s.Register(ctx, agentruntime.BackgroundService{Name: "one", Command: "unused"})
	if err != nil || events.calls != 1 {
		t.Fatalf("durable event inherited caller cancellation: %+v %v calls=%d", row, err, events.calls)
	}
	store.afterSave = nil
	if _, err := s.Stop(ctx, row.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled stop = %v", err)
	}
	if _, err := s.Get(t.Context(), row.ID); err != nil {
		t.Fatalf("cancelled caller poisoned Get: %v", err)
	}
	if _, err := s.List(t.Context()); err != nil {
		t.Fatalf("cancelled caller poisoned List: %v", err)
	}
	if err := s.Delete(t.Context(), row.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(t.Context(), row.ID); !errors.Is(err, agentruntime.ErrBackgroundServiceNotFound) {
		t.Fatalf("delete retained fault: %v", err)
	}
	if err := s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type barrierProcess struct {
	id      int
	done    chan struct{}
	entered chan<- int
	release <-chan struct{}
	once    sync.Once
}

func (h *barrierProcess) PID() int              { return h.id }
func (h *barrierProcess) PGID() int             { return h.id }
func (h *barrierProcess) Done() <-chan struct{} { return h.done }
func (h *barrierProcess) Err() error            { return nil }
func (h *barrierProcess) Stop(ctx context.Context) error {
	h.entered <- h.id
	select {
	case <-h.release:
		h.once.Do(func() { close(h.done) })
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestDaemonShutdownStopsIndependentProcessGroupsInParallel(t *testing.T) {
	entered, release := make(chan int, 2), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	runner := &handleRunner{handles: []application.ManagedProcess{
		&barrierProcess{id: 101, done: make(chan struct{}), entered: entered, release: release},
		&barrierProcess{id: 102, done: make(chan struct{}), entered: entered, release: release},
	}}
	s, err := application.NewDaemonSupervisor(&memoryServices{rows: map[string]agentruntime.BackgroundService{}}, runner, noScanner{}, &daemonEvents{}, daemonClock{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one", "two"} {
		row, err := s.Register(t.Context(), agentruntime.BackgroundService{Name: name, Command: "unused"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Start(t.Context(), row.ID); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Shutdown(ctx) }()
	for range 2 {
		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("shutdown serialized independent process groups")
		}
	}
	once.Do(func() { close(release) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type joinedProcess struct{ *barrierProcess }

func (h joinedProcess) Stop(context.Context) error {
	h.entered <- h.id
	<-h.release
	h.once.Do(func() { close(h.done) })
	return nil
}
func TestDaemonShutdownDeadlineStillJoinsOwnedStopAndMonitor(t *testing.T) {
	entered, release := make(chan int, 1), make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	handle := joinedProcess{&barrierProcess{id: 201, done: make(chan struct{}), entered: entered, release: release}}
	runner := &handleRunner{handles: []application.ManagedProcess{handle}}
	s, err := application.NewDaemonSupervisor(&memoryServices{rows: map[string]agentruntime.BackgroundService{}}, runner, noScanner{}, &daemonEvents{}, daemonClock{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	row, err := s.Register(t.Context(), agentruntime.BackgroundService{Name: "joined", Command: "unused"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(t.Context(), row.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Shutdown(ctx) }()
	<-entered
	<-ctx.Done()
	select {
	case err := <-done:
		t.Fatalf("shutdown returned while owned Stop still used persistence: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	once.Do(func() { close(release) })
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline error lost after join: %v", err)
	}
	select {
	case <-handle.Done():
	default:
		t.Fatal("owned monitor not joined")
	}
}
