package application

import (
	"context"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type BackgroundServiceStore interface {
	List(context.Context) ([]agentruntime.BackgroundService, error)
	Get(context.Context, string) (agentruntime.BackgroundService, error)
	Save(context.Context, agentruntime.BackgroundService) error
	Delete(context.Context, string) error
}

type ManagedProcess interface {
	PID() int
	PGID() int
	Done() <-chan struct{}
	Err() error
	Stop(context.Context) error
}

type BackgroundProcessRunner interface {
	Start(context.Context, agentruntime.BackgroundService) (ManagedProcess, error)
}

type ProcessScanner interface {
	Scan(context.Context) ([]agentruntime.DiscoveredProcess, error)
	Terminate(context.Context, int, string, bool) error
}

type BackgroundServiceEvents interface {
	PublishBackgroundService(context.Context, agentruntime.BackgroundService) error
}

type Clock interface{ Now() time.Time }
