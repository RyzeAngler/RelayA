//go:build unix

package procscan

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestGroupExitRequiresESRCHEvenAfterPermissionRace(t *testing.T) {
	attempt := 0
	err := waitForProcessGroupExit(t.Context(), func() error {
		attempt++
		switch attempt {
		case 1:
			return syscall.EPERM
		case 2:
			return nil // Still present.
		default:
			return syscall.ESRCH
		}
	})
	if err != nil || attempt != 3 {
		t.Fatalf("group confirmation after %d probes: %v", attempt, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	err = waitForProcessGroupExit(ctx, func() error {
		cancel()
		return syscall.EPERM
	})
	if !errors.Is(err, context.Canceled) || !errors.Is(err, syscall.EPERM) {
		t.Fatalf("unconfirmed group exit must report the observation failure: %v", err)
	}
}

func TestProcessObservationSkipsTransientPerProcessErrors(t *testing.T) {
	for _, err := range []error{os.ErrNotExist, syscall.ESRCH, syscall.EPERM, syscall.EACCES, syscall.EINVAL} {
		t.Run(err.Error(), func(t *testing.T) {
			if !skippableProcessError(fmt.Errorf("inspect process: %w", err)) {
				t.Fatalf("transient process error aborts full scan: %v", err)
			}
			scanner := &Scanner{aliases: map[string][]string{"pi": {"/known/native"}}}
			item := observation{Executable: "/known/native", Owner: strconv.Itoa(os.Getuid())}
			_, skip, scanErr := scanner.enrichIdentityUsing(item, func(int) (string, time.Time, []string, error) {
				return "", time.Time{}, nil, fmt.Errorf("query: %w", err)
			})
			if !skip || scanErr != nil {
				t.Fatalf("single unavailable process aborted snapshot: skip=%v err=%v", skip, scanErr)
			}
		})
	}
	if skippableProcessError(syscall.EIO) {
		t.Fatal("unexpected I/O corruption silently ignored")
	}
}

func TestProtectionRequiresReliableCreationIdentity(t *testing.T) {
	item := observation{PID: 123, PGID: 123, ParentPID: 1, TTY: "?"}
	if protectionReason(item, nil) == "" {
		t.Fatal("orphan with unknown creation identity is terminable")
	}
	item.Started = "123:456"
	if protectionReason(item, nil) != "" {
		t.Fatal("verified isolated orphan remains protected")
	}
}
