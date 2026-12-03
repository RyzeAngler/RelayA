package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func (s *DaemonSupervisor) Start(ctx context.Context, id string) (agentruntime.BackgroundService, error) {
	lock := s.operation(id)
	lock.Lock()
	defer lock.Unlock()
	return s.startLocked(ctx, id)
}

func (s *DaemonSupervisor) startLocked(ctx context.Context, id string) (agentruntime.BackgroundService, error) {
	s.mu.Lock()
	closing, active := s.closing, s.processes[id] != nil
	s.mu.Unlock()
	if closing {
		return agentruntime.BackgroundService{}, errors.New("daemon supervisor is shutting down")
	}
	service, err := s.store.Get(ctx, id)
	if err != nil {
		return service, err
	}
	if active {
		return service, nil
	}
	service.Status, service.LastError = "starting", ""
	if err := s.persist(ctx, &service); err != nil {
		return s.startFailure(ctx, service, err)
	}
	handle, err := s.runner.Start(ctx, service)
	if err != nil {
		if handle != nil {
			service.PID, service.PGID = handle.PID(), handle.PGID()
			s.trackProcess(id, handle)
			go s.monitor(context.WithoutCancel(ctx), id, handle)
		}
		return s.startFailure(ctx, service, err)
	}
	return s.markRunning(ctx, service, handle)
}

func (s *DaemonSupervisor) trackProcess(id string, handle ManagedProcess) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.processes[id] = handle
	delete(s.faults, id)
	s.monitors.Add(1)
}

func (s *DaemonSupervisor) markRunning(ctx context.Context, service agentruntime.BackgroundService, handle ManagedProcess) (agentruntime.BackgroundService, error) {
	now := s.clock.Now().UTC()
	service.Status, service.PID, service.PGID, service.StartedAt = "running", handle.PID(), handle.PGID(), &now
	s.trackProcess(service.ID, handle)
	if err := s.persist(ctx, &service); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		stopErr := handle.Stop(cleanupCtx)
		if stopErr == nil {
			s.mu.Lock()
			delete(s.processes, service.ID)
			s.mu.Unlock()
			s.monitors.Done()
		} else {
			go s.monitor(context.WithoutCancel(ctx), service.ID, handle)
		}
		return s.startFailure(ctx, service, errors.Join(err, stopErr))
	}
	go s.monitor(context.WithoutCancel(ctx), service.ID, handle)
	return service, nil
}

func (s *DaemonSupervisor) startFailure(ctx context.Context, service agentruntime.BackgroundService, cause error) (agentruntime.BackgroundService, error) {
	service.Status, service.LastError = "crashed", cause.Error()
	s.mu.Lock()
	owned := s.processes[service.ID]
	s.mu.Unlock()
	if owned == nil {
		service.PID, service.PGID = 0, 0
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return service, errors.Join(cause, s.persist(cleanupCtx, &service))
}

func (s *DaemonSupervisor) monitor(ctx context.Context, id string, handle ManagedProcess) {
	defer s.monitors.Done()
	<-handle.Done()
	lock := s.operation(id)
	lock.Lock()
	defer lock.Unlock()
	s.mu.Lock()
	owned := s.processes[id] == handle
	s.mu.Unlock()
	if !owned {
		return
	}
	service, err := s.store.Get(ctx, id)
	if err == nil {
		service.Status, service.PID, service.PGID = "crashed", 0, 0
		service.LastError = "background service exited unexpectedly"
		if exitErr := handle.Err(); exitErr != nil {
			service.LastError = exitErr.Error()
		}
		updateCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = s.persist(updateCtx, &service)
		cancel()
	}
	s.mu.Lock()
	delete(s.processes, id)
	if err != nil {
		s.faults[id] = fmt.Errorf("record background process exit: %w", err)
	}
	s.mu.Unlock()
	if err != nil {
		s.logger.Error("record background process exit failed", "service_id", id, "error", err)
	}
}

func (s *DaemonSupervisor) Stop(ctx context.Context, id string) (agentruntime.BackgroundService, error) {
	lock := s.operation(id)
	lock.Lock()
	defer lock.Unlock()
	return s.stopLocked(ctx, id)
}

func (s *DaemonSupervisor) stopLocked(ctx context.Context, id string) (agentruntime.BackgroundService, error) {
	service, err := s.store.Get(ctx, id)
	s.mu.Lock()
	handle := s.processes[id]
	s.mu.Unlock()
	if err != nil {
		if handle == nil {
			return service, err
		}
		stopErr := handle.Stop(ctx)
		if stopErr == nil {
			s.mu.Lock()
			delete(s.processes, id)
			s.mu.Unlock()
		}
		return service, s.persistenceFault(id, errors.Join(err, stopErr))
	}
	if handle == nil {
		service.Status, service.PID, service.PGID = "stopped", 0, 0
		return service, s.persist(ctx, &service)
	}
	service.Status = "stopping"
	persistErr := s.persist(ctx, &service)
	stopErr := handle.Stop(ctx)
	if stopErr != nil {
		service.Status, service.LastError = "crashed", stopErr.Error()
		updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return service, errors.Join(persistErr, stopErr, s.persist(updateCtx, &service))
	}
	s.mu.Lock()
	delete(s.processes, id)
	delete(s.faults, id)
	s.mu.Unlock()
	service.Status, service.PID, service.PGID, service.LastError = "stopped", 0, 0, ""
	updateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return service, errors.Join(persistErr, s.persist(updateCtx, &service))
}

func (s *DaemonSupervisor) Restart(ctx context.Context, id string) (agentruntime.BackgroundService, error) {
	lock := s.operation(id)
	lock.Lock()
	defer lock.Unlock()
	service, err := s.stopLocked(ctx, id)
	if err != nil {
		return service, err
	}
	return s.startLocked(ctx, id)
}
