package process

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
)

func (p *managed) Stop(ctx context.Context) error {
	p.stopMu.Lock()
	defer p.stopMu.Unlock()
	select {
	case <-p.done:
		return nil
	default:
	}
	p.treeMu.Lock()
	terminateErr := p.tree.Terminate()
	p.treeMu.Unlock()
	if proctree.IsProcessGone(terminateErr) {
		terminateErr = nil
	}
	timer := time.NewTimer(p.grace)
	defer timer.Stop()
	select {
	case <-p.done:
		return terminateErr
	case <-ctx.Done():
	case <-timer.C:
	}
	p.treeMu.Lock()
	killErr := p.tree.Kill()
	p.treeMu.Unlock()
	if proctree.IsProcessGone(killErr) {
		killErr = nil
	}
	reapTimer := time.NewTimer(2 * time.Second)
	defer reapTimer.Stop()
	select {
	case <-p.done:
		return errors.Join(terminateErr, killErr)
	case <-reapTimer.C:
		return errors.Join(terminateErr, killErr, fmt.Errorf("background process %d was not reaped", p.PID()))
	}
}
