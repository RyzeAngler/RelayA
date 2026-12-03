package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/wire"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/sqlite"
)

func TestHubSQLiteNanosecondTimesKeepDueFilteringAndOrderingChronological(t *testing.T) {
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	for i, delta := range []time.Duration{0, time.Nanosecond, time.Millisecond} {
		stamp := base.Add(delta)
		message := wire.NewOutbound(identity.NewHubID(), "task.create", []string{"zero", "nano", "milli"}[i], 1, []byte(`{}`), stamp)
		if err := store.Repositories().Wire.Insert(t.Context(), message); err != nil {
			t.Fatal(err)
		}
		if err := store.Repositories().Wire.MarkSent(t.Context(), message.ID, 1, stamp); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.Repositories().Wire.ListDue(t.Context(), base.Add(time.Nanosecond), 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("due=%+v err=%v", got, err)
	}
	if got[0].AggregateID != "zero" || got[1].AggregateID != "nano" {
		t.Fatalf("chronological order lost: %+v", got)
	}
}

func TestHubSQLiteAutomaticRollbackDoesNotPolluteBusinessOrCancellationError(t *testing.T) {
	for _, cause := range []error{context.Canceled, errors.New("business validation failed")} {
		t.Run(cause.Error(), func(t *testing.T) {
			store, err := sqlite.Open(filepath.Join(t.TempDir(), "hub.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := store.Close(); err != nil {
					t.Error(err)
				}
			})
			if err := store.Migrate(t.Context()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err = store.WithinTx(ctx, func(application.Repositories) error {
				cancel()
				// One DB connection: this query can proceed only after automatic
				// rollback releases the cancelled transaction's connection.
				probe, stop := context.WithTimeout(t.Context(), 2*time.Second)
				defer stop()
				if _, err := store.Repositories().Wire.ListDue(probe, time.Now(), 1); err != nil {
					return err
				}
				return cause
			})
			if err != cause || errors.Is(err, sql.ErrTxDone) {
				t.Fatalf("original error polluted: got=%v want=%v", err, cause)
			}
		})
	}
}
