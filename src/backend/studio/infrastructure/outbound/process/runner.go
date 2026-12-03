// Package process starts and reaps owned daemon process trees.
package process

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/processcmd"
	"github.com/suxuan/suxuan/src/backend/pkg/processenv"
	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type Runner struct{ gracePeriod, healthTimeout time.Duration }

func NewRunner(gracePeriod, healthTimeout time.Duration) (*Runner, error) {
	if gracePeriod <= 0 || healthTimeout <= 0 {
		return nil, errors.New("daemon process timeouts must be positive")
	}
	return &Runner{gracePeriod: gracePeriod, healthTimeout: healthTimeout}, nil
}

type managed struct {
	command *exec.Cmd
	tree    proctree.Tree
	grace   time.Duration
	done    chan struct{}
	stopMu  sync.Mutex
	treeMu  sync.Mutex
	err     error
	output  *boundedOutput
}

func (p *managed) PID() int              { return p.command.Process.Pid }
func (p *managed) PGID() int             { return processGroupID(p.command.Process.Pid) }
func (p *managed) Done() <-chan struct{} { return p.done }
func (p *managed) Err() error            { <-p.done; return p.err }

func (r *Runner) Start(ctx context.Context, service agentruntime.BackgroundService) (application.ManagedProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if service.PortHint > 0 && portOpen(ctx, service.PortHint) {
		return nil, errors.New("background service port is already in use")
	}
	command := exec.Command(service.Command, service.Args...)
	command.Dir = service.WorkingDir
	command.Env = processenv.WithoutManagementTokens(nil)
	command.WaitDelay = time.Second
	output := new(boundedOutput)
	command.Stdout, command.Stderr = output, output
	if err := processcmd.Prepare(command); err != nil {
		return nil, err
	}
	tree, err := proctree.New(command)
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, errors.Join(fmt.Errorf("start background service: %w", err), tree.Close())
	}
	if err := tree.Attach(command); err != nil {
		return nil, errors.Join(err, command.Process.Kill(), command.Wait(), tree.Close())
	}
	handle := &managed{command: command, tree: tree, grace: r.gracePeriod, done: make(chan struct{}), output: output}
	go handle.reap()
	if err := r.waitHealthy(ctx, handle, service.PortHint); err != nil {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), r.gracePeriod+3*time.Second)
		defer cancel()
		if stopErr := handle.Stop(cleanupCtx); stopErr != nil {
			return handle, errors.Join(err, stopErr)
		}
		return nil, err
	}
	return handle, nil
}

func (p *managed) reap() {
	waitErr := p.command.Wait()
	p.treeMu.Lock()
	killErr := p.tree.Kill()
	if proctree.IsProcessGone(killErr) {
		killErr = nil
	}
	p.err = errors.Join(waitErr, killErr, p.tree.Close())
	p.treeMu.Unlock()
	if p.err != nil && p.output.String() != "" {
		p.err = fmt.Errorf("background service: %w: %s", p.err, p.output.String())
	}
	close(p.done)
}

func (r *Runner) waitHealthy(ctx context.Context, p *managed, port int) error {
	if port == 0 {
		select {
		case <-p.done:
			return fmt.Errorf("background service exited during startup: %w", p.Err())
		default:
			return nil
		}
	}
	timer := time.NewTimer(r.healthTimeout)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		if portOpen(ctx, port) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.done:
			return fmt.Errorf("background service exited during startup: %w", p.Err())
		case <-timer.C:
			return errors.New("background service health check timed out")
		case <-ticker.C:
		}
	}
}

func portOpen(ctx context.Context, port int) bool {
	for _, host := range []string{"127.0.0.1", "::1"} {
		conn, err := (&net.Dialer{Timeout: 100 * time.Millisecond}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			return conn.Close() == nil
		}
	}
	return false
}
