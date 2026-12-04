package application

import (
	"fmt"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// requestCancel and beginTerminalCommit share one per-turn linearization point.
// The mutex is never held while a driver, repository or event publisher runs.
func (job *roomJob) requestCancel() error {
	job.terminalMu.Lock()
	defer job.terminalMu.Unlock()
	if job.terminalSaved {
		return nil
	}
	if job.terminalCommit {
		return fmt.Errorf("%w: room turn is committing its final state", chatroom.ErrConflict)
	}
	job.cancel()
	return nil
}

// After this point cancellation is rejected while terminal persistence finishes.
// A cancellation accepted first is reflected in the persisted turn status.
func (job *roomJob) beginTerminalCommit() error {
	job.terminalMu.Lock()
	defer job.terminalMu.Unlock()
	job.terminalCommit = true
	return job.context.Err()
}
