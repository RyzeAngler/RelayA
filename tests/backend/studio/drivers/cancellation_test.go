package drivers_test

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func cancellationLeavesOnly(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range joined.Unwrap() {
			if !cancellationLeavesOnly(child) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return cancellationLeavesOnly(wrapped.Unwrap())
	}
	return errors.Is(err, context.Canceled)
}

func TestStructuredDriverUserStopNormalizesItsRealExit130ToPureCancellation(t *testing.T) {
	for _, kind := range []string{"codex", "antigravity"} {
		t.Run(kind, func(t *testing.T) {
			driver, _ := fixtureDriver(t, kind, "cancel_exit")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "multi\nline prompt"}, func(event agentruntime.NormalizedStreamEvent) error {
				if event.Type == agentruntime.SessionStarted {
					cancel()
				}
				if event.Type == agentruntime.Cancelled {
					return context.Canceled
				}
				return nil
			})
			var exit *exec.ExitError
			if !cancellationLeavesOnly(err) || errors.As(err, &exit) {
				t.Fatalf("actual stop would mark agent error: %v", err)
			}
		})
	}
}

func TestStructuredDriverUserStopDoesNotHideIndependentStorageFailure(t *testing.T) {
	driver, _ := fixtureDriver(t, "codex", "cancel_exit")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	storageError := errors.New("fixture storage failed independently")
	err := driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(event agentruntime.NormalizedStreamEvent) error {
		if event.Type == agentruntime.SessionStarted {
			cancel()
			return storageError
		}
		return nil
	})
	if !errors.Is(err, storageError) || cancellationLeavesOnly(err) {
		t.Fatalf("stop swallowed independent stream/storage failure: %v", err)
	}
}

func TestStructuredDriverDeadlineRemainsFailure(t *testing.T) {
	driver, _ := fixtureDriver(t, "codex", "cancel_exit")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err := driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(agentruntime.NormalizedStreamEvent) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) || cancellationLeavesOnly(err) {
		t.Fatalf("deadline misclassified as user stop: %v", err)
	}
}
