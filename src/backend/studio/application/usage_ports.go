package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

type UsageStore interface {
	HistoricalAgentTypes(context.Context) ([]string, error)
	HasUsage(context.Context, string) (bool, error)
	SaveUsage(context.Context, usage.Record) error
	SaveCapability(context.Context, string, usage.CapabilityUsageItem) error
	CumulativeUsage(context.Context, string) (usage.Counters, error)
	AggregateUsage(context.Context, usage.Filter) (usage.Aggregate, error)
	ListCapabilities(context.Context, usage.Filter) ([]usage.CapabilityUsageItem, error)
}
type QuotaStore interface {
	ListQuotas(context.Context, string) ([]usage.QuotaPoolSnapshot, error)
	SaveQuota(context.Context, usage.QuotaPoolSnapshot) error
}
type QuotaObserver interface {
	ObserveQuotas(context.Context) ([]usage.QuotaPoolSnapshot, error)
}
