package application

import (
	"context"
	"sort"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

// WithIdleAgents makes removal atomic against turn scheduling and rollover.
// Busy work is left intact so the caller can stop it before removing history.
func (o *RoomOrchestrator) WithIdleAgents(ctx context.Context, ids []string, remove func() error) error {
	o.mu.Lock()
	for _, id := range ids {
		if o.terminalAttached(id) {
			o.mu.Unlock()
			return chatroom.ErrAgentAttachedTUI
		}
		if o.workers[id] != nil {
			o.mu.Unlock()
			return chatroom.ErrAgentBusy
		}
	}
	o.mu.Unlock()
	ordered := append([]string(nil), ids...)
	sort.Strings(ordered)
	releases := []func(){}
	defer func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}()
	for _, id := range ordered {
		release, err := o.config.Gate.Acquire(ctx, id)
		if err != nil {
			return err
		}
		releases = append(releases, release)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, id := range ordered {
		if o.terminalAttached(id) {
			return chatroom.ErrAgentAttachedTUI
		}
		if o.workers[id] != nil {
			return chatroom.ErrAgentBusy
		}
	}
	return remove()
}
