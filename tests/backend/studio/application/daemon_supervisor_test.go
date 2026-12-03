//go:build unix

package application_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	daemonprocess "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/process"
)

type memoryServices struct {
	mu   sync.Mutex
	rows map[string]agentruntime.BackgroundService
	fail error
}

func (m *memoryServices) List(context.Context) ([]agentruntime.BackgroundService, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return nil, m.fail
	}
	rows := []agentruntime.BackgroundService{}
	for _, row := range m.rows {
		rows = append(rows, row)
	}
	return rows, nil
}
func (m *memoryServices) Get(_ context.Context, id string) (agentruntime.BackgroundService, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return agentruntime.BackgroundService{}, m.fail
	}
	row, ok := m.rows[id]
	if !ok {
		return row, agentruntime.ErrBackgroundServiceNotFound
	}
	return row, nil
}
func (m *memoryServices) Save(_ context.Context, row agentruntime.BackgroundService) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	for id, existing := range m.rows {
		if id != row.ID && existing.Name == row.Name {
			return agentruntime.ErrBackgroundServiceConflict
		}
	}
	m.rows[row.ID] = row
	return nil
}
func (m *memoryServices) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	delete(m.rows, id)
	return nil
}

type daemonEvents struct {
	mu       sync.Mutex
	statuses []string
	fail     error
}

func (e *daemonEvents) PublishBackgroundService(_ context.Context, s agentruntime.BackgroundService) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.statuses = append(e.statuses, s.Status)
	return e.fail
}

type daemonClock struct{}

func (daemonClock) Now() time.Time { return time.Now() }

type noScanner struct{}

func (noScanner) Scan(context.Context) ([]agentruntime.DiscoveredProcess, error) {
	return []agentruntime.DiscoveredProcess{}, nil
}
func (noScanner) Terminate(context.Context, int, string, bool) error {
	return agentruntime.ErrProcessIdentityChanged
}

func supervisor(t *testing.T) (*application.DaemonSupervisor, *memoryServices, *daemonEvents) {
	t.Helper()
	store := &memoryServices{rows: make(map[string]agentruntime.BackgroundService)}
	events := new(daemonEvents)
	runner, err := daemonprocess.NewRunner(150*time.Millisecond, 250*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	service, err := application.NewDaemonSupervisor(store, runner, noScanner{}, events, daemonClock{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := service.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	})
	return service, store, events
}
func eventually(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if check() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}
func gone(pid int) bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }
func childPID(t *testing.T, file string) int {
	t.Helper()
	var pid int
	eventually(t, func() bool {
		value, err := os.ReadFile(file)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(value)))
		return err == nil && pid > 0
	})
	return pid
}
func longService(file string) agentruntime.BackgroundService {
	return agentruntime.BackgroundService{Name: "fixture", Command: "/bin/sh", Args: []string{"-c", `trap 'kill "$child" 2>/dev/null; wait "$child"; exit 0' TERM; sleep 60 & child=$!; echo "$child" > "$1"; wait "$child"`, "fixture", file}}
}

func TestDaemonLifecycleReapsTreeAndRestartChangesPID(t *testing.T) {
	s, _, events := supervisor(t)
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "child.pid")
	registered, err := s.Register(ctx, longService(file))
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Start(ctx, registered.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != "running" || first.PID <= 0 || first.PGID != first.PID {
		t.Fatalf("invalid running state: %+v", first)
	}
	firstChild := childPID(t, file)
	second, err := s.Restart(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.PID == first.PID {
		t.Fatal("restart reused PID")
	}
	eventually(t, func() bool { return gone(first.PID) && gone(firstChild) })
	var secondChild int
	eventually(t, func() bool {
		value, err := os.ReadFile(file)
		if err != nil {
			return false
		}
		secondChild, _ = strconv.Atoi(strings.TrimSpace(string(value)))
		return secondChild != firstChild && secondChild > 0
	})
	stopped, err := s.Stop(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Status != "stopped" || stopped.PID != 0 || stopped.PGID != 0 {
		t.Fatalf("invalid stopped state: %+v", stopped)
	}
	eventually(t, func() bool { return gone(second.PID) && gone(secondChild) })
	events.mu.Lock()
	states := strings.Join(events.statuses, ",")
	events.mu.Unlock()
	if !strings.Contains(states, "starting,running,stopping,stopped") {
		t.Fatalf("missing transitions: %s", states)
	}
	if err := s.Delete(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, first.ID); !errors.Is(err, agentruntime.ErrBackgroundServiceNotFound) {
		t.Fatalf("deleted service: %v", err)
	}
}

func TestDaemonRecoverNeverSignalsPersistedPID(t *testing.T) {
	s, store, _ := supervisor(t)
	ctx := context.Background()
	store.rows["stale"] = agentruntime.BackgroundService{ID: "stale", Status: "running", PID: os.Getpid(), PGID: os.Getpid()}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	row, err := s.Get(ctx, "stale")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "crashed" || row.PID != 0 || !strings.Contains(row.LastError, "ownership") {
		t.Fatalf("unexpected recovery: %+v", row)
	}
	if err := syscall.Kill(os.Getpid(), 0); err != nil {
		t.Fatalf("persisted PID was affected: %v", err)
	}
}

func TestDaemonUnexpectedExitAndStoreErrorsAreVisible(t *testing.T) {
	s, store, _ := supervisor(t)
	ctx := context.Background()
	service, err := s.Register(ctx, agentruntime.BackgroundService{Name: "failure", Command: "/bin/sh", Args: []string{"-c", "sleep 0.05; echo fixture-error >&2; exit 7"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, service.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool {
		row, err := s.Get(ctx, service.ID)
		return err == nil && row.Status == "crashed" && strings.Contains(row.LastError, "fixture-error")
	})
	sentinel := errors.New("fixture store unavailable")
	store.mu.Lock()
	store.fail = sentinel
	store.mu.Unlock()
	if _, err := s.List(ctx); !errors.Is(err, sentinel) {
		t.Fatalf("store error lost: %v", err)
	}
	if _, err := s.Start(ctx, service.ID); !errors.Is(err, sentinel) {
		t.Fatalf("start store error lost: %v", err)
	}
	store.mu.Lock()
	store.fail = nil
	store.mu.Unlock()
}

func TestDaemonInvalidConfigurationAndStartupFailure(t *testing.T) {
	s, _, events := supervisor(t)
	ctx := context.Background()
	if _, err := s.Register(ctx, agentruntime.BackgroundService{Name: "empty"}); !errors.Is(err, agentruntime.ErrInvalidBackgroundService) {
		t.Fatalf("invalid config error: %v", err)
	}
	service, err := s.Register(ctx, agentruntime.BackgroundService{Name: "missing", Command: filepath.Join(t.TempDir(), "missing")})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := s.Start(ctx, service.ID)
	if err == nil || failed.Status != "crashed" || failed.PID != 0 {
		t.Fatalf("startup failure: %+v %v", failed, err)
	}
	events.mu.Lock()
	events.fail = fmt.Errorf("fixture events overflow")
	events.mu.Unlock()
	failedEvent, eventErr := s.Register(ctx, agentruntime.BackgroundService{Name: "event-fail", Command: "/bin/sh"})
	if err := eventErr; err == nil || !strings.Contains(err.Error(), "events overflow") {
		t.Fatalf("event error hidden: %v", err)
	}
	events.mu.Lock()
	events.fail = nil
	events.mu.Unlock()
	if _, err := s.Stop(ctx, failedEvent.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.TerminateDiscovered(ctx, os.Getpid(), "forged", false); !errors.Is(err, agentruntime.ErrProcessConfirmationRequired) {
		t.Fatalf("missing confirmation guard: %v", err)
	}
}

func TestDaemonDeleteStopsOwnedProcessBeforeRemovingConfiguration(t *testing.T) {
	s, _, _ := supervisor(t)
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "child.pid")
	registered, err := s.Register(ctx, longService(file))
	if err != nil {
		t.Fatal(err)
	}
	running, err := s.Start(ctx, registered.ID)
	if err != nil {
		t.Fatal(err)
	}
	child := childPID(t, file)
	if err := s.Delete(ctx, registered.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return gone(running.PID) && gone(child) })
	if _, err := s.Get(ctx, registered.ID); !errors.Is(err, agentruntime.ErrBackgroundServiceNotFound) {
		t.Fatalf("delete did not remove configuration: %v", err)
	}
}

func TestDaemonShutdownStillStopsOwnedTreeWhenStoreFails(t *testing.T) {
	s, store, _ := supervisor(t)
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "child.pid")
	registered, err := s.Register(ctx, longService(file))
	if err != nil {
		t.Fatal(err)
	}
	running, err := s.Start(ctx, registered.ID)
	if err != nil {
		t.Fatal(err)
	}
	child := childPID(t, file)
	sentinel := errors.New("store unavailable during shutdown")
	store.mu.Lock()
	store.fail = sentinel
	store.mu.Unlock()
	if err := s.Shutdown(ctx); !errors.Is(err, sentinel) {
		t.Fatalf("shutdown lost persistence failure: %v", err)
	}
	eventually(t, func() bool { return gone(running.PID) && gone(child) })
	store.mu.Lock()
	store.fail = nil
	store.mu.Unlock()
	if _, err := s.Stop(ctx, registered.ID); err != nil {
		t.Fatal(err)
	}
}

func TestDaemonHealthTimeoutKillsUnreadyProcessTree(t *testing.T) {
	s, _, _ := supervisor(t)
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "child.pid")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	spec := longService(file)
	spec.PortHint = port
	registered, err := s.Register(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := s.Start(ctx, registered.ID)
	if err == nil || !strings.Contains(err.Error(), "health check timed out") || failed.Status != "crashed" || failed.PID != 0 {
		t.Fatalf("unready daemon: %+v %v", failed, err)
	}
	child := childPID(t, file)
	eventually(t, func() bool { return gone(child) })
}

func TestDaemonStopEscalatesWhenProcessTreeIgnoresTERM(t *testing.T) {
	s, _, _ := supervisor(t)
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "child.pid")
	spec := agentruntime.BackgroundService{Name: "ignores-term", Command: "/bin/sh", Args: []string{"-c", `trap '' TERM; sleep 60 & child=$!; echo "$child" > "$1"; wait "$child"`, "fixture", file}}
	registered, err := s.Register(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	running, err := s.Start(ctx, registered.ID)
	if err != nil {
		t.Fatal(err)
	}
	child := childPID(t, file)
	stopped, err := s.Stop(ctx, registered.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Status != "stopped" {
		t.Fatalf("unexpected state: %+v", stopped)
	}
	eventually(t, func() bool { return gone(running.PID) && gone(child) })
}

func TestDaemonDuplicateNameConflictDoesNotPoisonListOrShutdown(t *testing.T) {
	s, _, events := supervisor(t)
	ctx := context.Background()
	first, err := s.Register(ctx, agentruntime.BackgroundService{Name: "unique-daemon", Command: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	duplicate, err := s.Register(ctx, agentruntime.BackgroundService{Name: "unique-daemon", Command: "/bin/sh"})
	if !errors.Is(err, agentruntime.ErrBackgroundServiceConflict) {
		t.Fatalf("duplicate name: %v", err)
	}
	if duplicate.ID == first.ID {
		t.Fatal("fixture did not exercise distinct generated registration IDs")
	}
	services, err := s.List(ctx)
	if err != nil {
		t.Fatalf("business conflict poisoned list: %v", err)
	}
	if len(services) != 1 || services[0].ID != first.ID {
		t.Fatalf("rejected registration changed stored services: %+v", services)
	}
	events.mu.Lock()
	count := len(events.statuses)
	events.mu.Unlock()
	if count != 1 {
		t.Fatalf("rejected registration published a state: %d", count)
	}
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("business conflict poisoned shutdown: %v", err)
	}
}
