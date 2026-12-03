// Package lifecycle preserves operational failures during normal cancellation.
package lifecycle

import (
	"context"
	"errors"
)

// WithoutCancellation removes only cancellation-only causes. In particular, a
// joined repository failure must not disappear because another cause cancelled.
func WithoutCancellation(err error) error {
	if err == nil || err == context.Canceled {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var failures []error
		for _, cause := range joined.Unwrap() {
			failures = append(failures, WithoutCancellation(cause))
		}
		return errors.Join(failures...)
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		if cause := wrapped.Unwrap(); cause != nil && WithoutCancellation(cause) == nil {
			return nil
		}
	}
	return err
}
