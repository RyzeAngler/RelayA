// Package application defines the Studio use cases and their consumed ports.
package application

import (
	"context"
	"errors"
	"fmt"
)

// HealthStore is the database liveness capability required by Studio health.
type HealthStore interface {
	PingContext(context.Context) error
}

// HealthChecker is the health capability consumed by Studio transports.
type HealthChecker interface {
	CheckHealth(context.Context) error
}

// HealthService reports readiness only when its own database is reachable.
type HealthService struct {
	store HealthStore
}

// NewHealthService requires the independent Studio store.
func NewHealthService(store HealthStore) (*HealthService, error) {
	if store == nil {
		return nil, errors.New("studio health store is required")
	}
	return &HealthService{store: store}, nil
}

// CheckHealth checks the live connection rather than returning a cached status.
func (s *HealthService) CheckHealth(ctx context.Context) error {
	if err := s.store.PingContext(ctx); err != nil {
		return fmt.Errorf("check studio database: %w", err)
	}
	return nil
}
