package application

import (
	"context"
	"errors"
)

// Shutdown retains deadline errors but joins every process and monitor it owns
// before the caller can close persistence beneath those goroutines.
func (s *DaemonSupervisor) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	ids := make([]string, 0, len(s.operations))
	for id := range s.operations {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	results := make(chan error, len(ids))
	for _, id := range ids {
		go func(id string) { results <- s.stopOwned(ctx, id) }(id)
	}
	failures := waitOwnedStops(ctx, results, len(ids))
	done := make(chan struct{})
	go func() { s.monitors.Wait(); close(done) }()
	select {
	case <-ctx.Done():
		<-done
	case <-done:
	}
	s.mu.Lock()
	for _, err := range s.faults {
		failures = append(failures, err)
	}
	s.mu.Unlock()
	return errors.Join(append(failures, ctx.Err())...)
}
func (s *DaemonSupervisor) stopOwned(ctx context.Context, id string) error {
	lock := s.operation(id)
	lock.Lock()
	defer lock.Unlock()
	s.mu.Lock()
	active := s.processes[id] != nil
	s.mu.Unlock()
	if !active {
		return nil
	}
	_, err := s.stopLocked(ctx, id)
	return err
}
func waitOwnedStops(ctx context.Context, results <-chan error, count int) []error {
	failures := []error{}
	deadline := ctx.Done()
	for count > 0 {
		select {
		case err := <-results:
			count--
			if err != nil {
				failures = append(failures, err)
			}
		case <-deadline:
			// Disabling the ready channel avoids a busy loop while owners finish.
			deadline = nil
		}
	}
	return failures
}
