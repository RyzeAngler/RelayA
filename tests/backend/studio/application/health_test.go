package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
)

type healthStore struct {
	context context.Context
	err     error
}

func (s *healthStore) PingContext(ctx context.Context) error {
	s.context = ctx
	return s.err
}

func TestHealthServiceRequiresStoreAndPropagatesCheck(t *testing.T) {
	if _, err := application.NewHealthService(nil); err == nil {
		t.Fatal("missing store was accepted")
	}
	for _, test := range []struct {
		name string
		err  error
	}{
		{"healthy", nil},
		{"database unavailable", errors.New("database closed")},
		{"cancelled", context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &healthStore{err: test.err}
			service, err := application.NewHealthService(store)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err = service.CheckHealth(ctx)
			if !errors.Is(err, test.err) {
				t.Fatalf("health = %v, want %v", err, test.err)
			}
			if store.context != ctx {
				t.Fatal("health did not propagate caller context")
			}
		})
	}
}
