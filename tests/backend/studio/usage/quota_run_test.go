package usage_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

type transientQuotaStore struct{ saves int }

func (s *transientQuotaStore) SaveQuota(context.Context, usage.QuotaPoolSnapshot) error {
	s.saves++
	if s.saves == 1 {
		return errors.New("temporary SQLite busy")
	}
	return nil
}
func (*transientQuotaStore) ListQuotas(context.Context, string) ([]usage.QuotaPoolSnapshot, error) {
	return []usage.QuotaPoolSnapshot{}, nil
}

func TestQuotaRunRetriesTransientPersistenceFailureWithoutExiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &transientQuotaStore{}
		observed := make(chan struct{}, 2)
		observer := quotaObserverFunc(func(context.Context) ([]usage.QuotaPoolSnapshot, error) {
			observed <- struct{}{}
			return []usage.QuotaPoolSnapshot{{Provider: "codex", PoolName: "one"}}, nil
		})
		poller, err := application.NewQuotaPoller(store, observer, slog.New(slog.NewTextHandler(io.Discard, nil)))
		mustUsage(t, err)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- poller.Run(ctx) }()
		<-observed
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("transient persistence failure stopped quota loop: %v", err)
		default:
		}
		<-observed // synctest advances the real 30-second timer virtually.
		synctest.Wait()
		if store.saves != 2 {
			t.Fatalf("next cycle was not retried: saves=%d", store.saves)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel did not stop quota loop: %v", err)
		}
	})
}
