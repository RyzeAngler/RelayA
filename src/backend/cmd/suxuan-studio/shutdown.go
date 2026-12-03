package main

import (
	"context"
	"errors"
	"time"
)

const runtimeShutdownBudget = 8 * time.Second

type runtimeShutdownTask interface{ Shutdown(context.Context) error }

// Each owner receives its full budget even if a different owner times out.
func shutdownRuntime(ctx context.Context, budget time.Duration, tasks ...runtimeShutdownTask) error {
	results := make(chan error, len(tasks))
	for _, task := range tasks {
		go func(owner runtimeShutdownTask) {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
			defer cancel()
			results <- owner.Shutdown(cleanup)
		}(task)
	}
	failures := make([]error, 0, len(tasks))
	for range tasks {
		failures = append(failures, <-results)
	}
	return errors.Join(failures...)
}
