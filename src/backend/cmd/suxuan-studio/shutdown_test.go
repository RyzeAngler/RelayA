package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

type shutdownFunc func(context.Context) error

func (f shutdownFunc) Shutdown(ctx context.Context) error { return f(ctx) }

func TestRuntimeShutdownStartsIndependentOwnersAndJoinsFailuresAfterRootCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	failure := errors.New("owner shutdown failed")
	owner := shutdownFunc(func(ctx context.Context) error {
		if ctx.Err() != nil {
			return errors.New("cleanup inherited root cancellation")
		}
		entered <- struct{}{}
		select {
		case <-release:
			return failure
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	done := make(chan error, 1)
	go func() { done <- shutdownRuntime(ctx, time.Second, owner, owner) }()
	for range 2 {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("shutdown owners were serialized")
		}
	}
	close(release)
	if err := <-done; !errors.Is(err, failure) || errors.Is(err, context.Canceled) {
		t.Fatalf("shutdown errors=%v", err)
	}
}
