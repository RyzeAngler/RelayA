package application

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

type QuotaPoller struct {
	store      QuotaStore
	observer   QuotaObserver
	logger     *slog.Logger
	mu         sync.Mutex
	diagnostic string
}

func NewQuotaPoller(store QuotaStore, observer QuotaObserver, logger *slog.Logger) (*QuotaPoller, error) {
	if store == nil || observer == nil || logger == nil {
		return nil, errors.New("quota store, observer and logger are required")
	}
	return &QuotaPoller{store: store, observer: observer, logger: logger}, nil
}
func (p *QuotaPoller) Diagnostic() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.diagnostic != "" {
		return "配额来源暂不可用"
	}
	return ""
}
func (p *QuotaPoller) Refresh(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	values, observeErr := p.observer.ObserveQuotas(ctx)
	if observeErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		previous, err := p.store.ListQuotas(ctx, "")
		if err != nil {
			return err
		}
		for _, value := range previous {
			value.Stale = true
			value.SourceNote = "配额来源暂不可用，保留上次快照"
			if err := p.store.SaveQuota(ctx, value); err != nil {
				return err
			}
		}
		if p.diagnostic != observeErr.Error() {
			p.logger.Warn("local quota observer unavailable", "error", observeErr)
		}
		p.diagnostic = observeErr.Error()
		return nil
	}
	for _, value := range values {
		if err := p.store.SaveQuota(ctx, value); err != nil {
			return err
		}
	}
	if err := p.markMissingPools(ctx, values); err != nil {
		return err
	}
	p.diagnostic = ""
	return nil
}

func (p *QuotaPoller) markMissingPools(ctx context.Context, values []usage.QuotaPoolSnapshot) error {
	previous, err := p.store.ListQuotas(ctx, "")
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(values))
	for _, value := range values {
		present[value.Provider+"\x00"+value.PoolName] = true
	}
	for _, value := range previous {
		if present[value.Provider+"\x00"+value.PoolName] {
			continue
		}
		value.Stale = true
		value.SourceNote = "最新配额源未包含该配额池，保留上次快照"
		if err := p.store.SaveQuota(ctx, value); err != nil {
			return err
		}
	}
	return nil
}
func (p *QuotaPoller) Run(ctx context.Context) error {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if err := p.Refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p.logger.Error("quota refresh failed; retrying next cycle", "error", err)
			p.mu.Lock()
			p.diagnostic = err.Error()
			p.mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
