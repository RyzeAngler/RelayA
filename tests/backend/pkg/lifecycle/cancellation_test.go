package lifecycle_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/suxuan/suxuan/src/backend/pkg/lifecycle"
)

type terminalError struct{}

func (terminalError) Error() string { return "terminal failure" }
func (terminalError) Unwrap() error { return nil }

func TestShutdownCancellationDoesNotHideJoinedRepositoryOrDeadlineFailures(t *testing.T) {
	failure := errors.New("repository commit failed")
	for _, err := range []error{nil, context.Canceled, fmt.Errorf("service: %w", context.Canceled), errors.Join(context.Canceled, context.Canceled)} {
		if got := lifecycle.WithoutCancellation(err); got != nil {
			t.Errorf("pure cancellation retained: %v", got)
		}
	}
	for _, err := range []error{failure, errors.Join(context.Canceled, failure), fmt.Errorf("service: %w", errors.Join(context.Canceled, failure)), errors.Join(context.Canceled, context.DeadlineExceeded)} {
		got := lifecycle.WithoutCancellation(err)
		want := failure
		if errors.Is(err, context.DeadlineExceeded) {
			want = context.DeadlineExceeded
		}
		if !errors.Is(got, want) {
			t.Errorf("shutdown failure lost: original=%v filtered=%v", err, got)
		}
	}
	if got := lifecycle.WithoutCancellation(terminalError{}); got == nil {
		t.Fatal("nil-unwrapping failure was discarded")
	}
}
