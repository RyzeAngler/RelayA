package application

import (
	"context"
	"math"
	"path/filepath"
	"sync"

	"golang.org/x/sync/semaphore"
)

// WorkspaceLock coordinates turns across every room sharing a project directory.
type WorkspaceLock struct {
	mu       sync.Mutex
	projects map[string]*workspaceLease
}

type workspaceLease struct {
	semaphore *semaphore.Weighted
	users     int
}

func NewWorkspaceLock() *WorkspaceLock {
	return &WorkspaceLock{projects: make(map[string]*workspaceLease)}
}

// AcquireChat admits ordinary chat turns together while excluding plan execution.
func (lock *WorkspaceLock) AcquireChat(ctx context.Context, projectRoot string) (func(), error) {
	return lock.acquire(ctx, projectRoot, 1)
}

// AcquirePlan reserves the project for a single plan turn and its artifact commit.
func (lock *WorkspaceLock) AcquirePlan(ctx context.Context, projectRoot string) (func(), error) {
	return lock.acquire(ctx, projectRoot, math.MaxInt64)
}

func (lock *WorkspaceLock) acquire(ctx context.Context, projectRoot string, weight int64) (func(), error) {
	root, err := filepath.EvalSymlinks(projectRoot)
	if err != nil {
		return nil, err
	}
	lock.mu.Lock()
	lease := lock.projects[root]
	if lease == nil {
		lease = &workspaceLease{semaphore: semaphore.NewWeighted(math.MaxInt64)}
		lock.projects[root] = lease
	}
	lease.users++
	lock.mu.Unlock()

	releaseUser := func() {
		lock.mu.Lock()
		defer lock.mu.Unlock()
		lease.users--
		if lease.users == 0 {
			delete(lock.projects, root)
		}
	}
	if err := lease.semaphore.Acquire(ctx, weight); err != nil {
		releaseUser()
		return nil, err
	}
	return sync.OnceFunc(func() { lease.semaphore.Release(weight); releaseUser() }), nil
}
