package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

// DaemonSupervisor owns only processes it starts. Persisted PIDs are never
// adopted after restart, because a PID without ownership is not a safe handle.
type DaemonSupervisor struct {
	store      BackgroundServiceStore
	runner     BackgroundProcessRunner
	scanner    ProcessScanner
	events     BackgroundServiceEvents
	clock      Clock
	logger     *slog.Logger
	mu         sync.Mutex
	operations map[string]*sync.Mutex
	processes  map[string]ManagedProcess
	faults     map[string]error
	monitors   sync.WaitGroup
	closing    bool
}

func NewDaemonSupervisor(store BackgroundServiceStore, runner BackgroundProcessRunner, scanner ProcessScanner,
	events BackgroundServiceEvents, clock Clock, logger *slog.Logger) (*DaemonSupervisor, error) {
	if store == nil || runner == nil || scanner == nil || events == nil || clock == nil || logger == nil {
		return nil, errors.New("daemon supervisor requires store, runner, scanner, events, clock and logger")
	}
	return &DaemonSupervisor{store: store, runner: runner, scanner: scanner, events: events, clock: clock, logger: logger,
		operations: make(map[string]*sync.Mutex), processes: make(map[string]ManagedProcess), faults: make(map[string]error)}, nil
}

func (s *DaemonSupervisor) operation(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.operations[id] == nil {
		s.operations[id] = new(sync.Mutex)
	}
	return s.operations[id]
}

func (s *DaemonSupervisor) persist(ctx context.Context, service *agentruntime.BackgroundService) error {
	service.UpdatedAt = s.clock.Now().UTC()
	if err := s.store.Save(ctx, *service); err != nil {
		return s.persistenceFault(service.ID, fmt.Errorf("save background service %s: %w", service.ID, err))
	}
	publication, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := s.events.PublishBackgroundService(publication, *service); err != nil {
		return s.persistenceFault(service.ID, fmt.Errorf("publish background service %s: %w", service.ID, err))
	}
	s.persistenceFault(service.ID, nil)
	return nil
}

func (s *DaemonSupervisor) persistenceFault(id string, err error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		delete(s.faults, id)
	} else if s.processes[id] == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		return err
	} else {
		s.faults[id] = err
	}
	return err
}

func (s *DaemonSupervisor) Register(ctx context.Context, service agentruntime.BackgroundService) (agentruntime.BackgroundService, error) {
	if err := validateBackgroundService(service); err != nil {
		return service, fmt.Errorf("%w: %w", agentruntime.ErrInvalidBackgroundService, err)
	}
	if service.ID == "" {
		service.ID = uuid.NewString()
	}
	lock := s.operation(service.ID)
	lock.Lock()
	defer lock.Unlock()
	if _, err := s.store.Get(ctx, service.ID); err == nil {
		return service, agentruntime.ErrBackgroundServiceConflict
	} else if !errors.Is(err, agentruntime.ErrBackgroundServiceNotFound) {
		return service, err
	}
	service.Status, service.PID, service.PGID, service.StartedAt, service.LastError = "stopped", 0, 0, nil, ""
	service.UpdatedAt = s.clock.Now().UTC()
	if service.Args == nil {
		service.Args = []string{}
	}
	err := s.persist(ctx, &service)
	if errors.Is(err, agentruntime.ErrBackgroundServiceConflict) {
		// A rejected registration created no runtime to recover. Preserve the
		// conflict response without poisoning unrelated service reads or shutdown.
		s.persistenceFault(service.ID, nil)
	}
	return service, err
}

func validateBackgroundService(service agentruntime.BackgroundService) error {
	if strings.TrimSpace(service.Name) == "" || strings.TrimSpace(service.Command) == "" {
		return errors.New("service name and command are required")
	}
	if strings.ContainsRune(service.Command, 0) || service.PortHint < 0 || service.PortHint > 65535 {
		return errors.New("invalid background service command or port")
	}
	if service.WorkingDir != "" && !filepath.IsAbs(service.WorkingDir) {
		return errors.New("background service working directory must be absolute")
	}
	for _, arg := range service.Args {
		if strings.ContainsRune(arg, 0) {
			return errors.New("background service argument contains nul")
		}
	}
	return nil
}

func (s *DaemonSupervisor) Get(ctx context.Context, id string) (agentruntime.BackgroundService, error) {
	s.mu.Lock()
	fault := s.faults[id]
	s.mu.Unlock()
	if fault != nil {
		return agentruntime.BackgroundService{}, fault
	}
	return s.store.Get(ctx, id)
}

func (s *DaemonSupervisor) List(ctx context.Context) ([]agentruntime.BackgroundService, error) {
	s.mu.Lock()
	var failures []error
	for _, err := range s.faults {
		failures = append(failures, err)
	}
	s.mu.Unlock()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	return s.store.List(ctx)
}

func (s *DaemonSupervisor) Delete(ctx context.Context, id string) error {
	lock := s.operation(id)
	lock.Lock()
	defer lock.Unlock()
	if _, err := s.stopLocked(ctx, id); err != nil {
		return err
	}
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	s.persistenceFault(id, nil)
	return nil
}

func (s *DaemonSupervisor) Discover(ctx context.Context) ([]agentruntime.DiscoveredProcess, error) {
	return s.scanner.Scan(ctx)
}
func (s *DaemonSupervisor) TerminateDiscovered(ctx context.Context, pid int, identity string, confirmed bool) error {
	if !confirmed {
		return agentruntime.ErrProcessConfirmationRequired
	}
	return s.scanner.Terminate(ctx, pid, identity, confirmed)
}

func (s *DaemonSupervisor) Recover(ctx context.Context) error {
	services, err := s.store.List(ctx)
	if err != nil {
		return err
	}
	for _, service := range services {
		if service.Status == "running" || service.Status == "starting" || service.Status == "stopping" {
			service.Status, service.PID, service.PGID = "crashed", 0, 0
			service.LastError = "Studio restarted; previous process ownership is unavailable; inspect discovered processes"
			if err := s.persist(ctx, &service); err != nil {
				return err
			}
		}
	}
	return nil
}
