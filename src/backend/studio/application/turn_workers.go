package application

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type roomJob struct {
	run            chatroom.Run
	turn           chatroom.Turn
	before         []string
	loadedMessage  bool
	context        context.Context
	cancel         context.CancelFunc
	room           chatroom.Room
	project        chatroom.Project
	submissionID   string
	agentID        string
	prompt         string
	terminalMu     sync.Mutex
	terminalCommit bool

	streamEdits    chan streamEdit
	streamDone     chan struct{}
	message        chatroom.RoomMessage
	text           strings.Builder
	pendingText    strings.Builder
	lastFlush      time.Time
	flushTimer     *time.Timer
	observationSeq int64
	driverStarted  bool
	nativeError    bool
	finalText      string
}
type roomWorker struct {
	queue   []*roomJob
	current *roomJob
}
type TurnRunner struct {
	Interactions NativeInteractions
	writers      sessionWriters
	registry     map[string]*roomJob
	notices      turnNotices
	advance      func(context.Context, string) error
	reserved     map[string]bool
	workspaces   *WorkspaceLock
	config       RoomServiceConfig
	mu           sync.Mutex
	workers      map[string]*roomWorker
	terminals    map[string]int
	active       map[string]*roomJob
	faults       map[string]error
	closed       bool
	wait         sync.WaitGroup
}

func (o *TurnRunner) work(id string, worker *roomWorker) {
	defer o.wait.Done()
	for {
		o.mu.Lock()
		if len(worker.queue) == 0 {
			delete(o.workers, id)
			o.mu.Unlock()
			return
		}
		job := worker.queue[0]
		worker.queue = worker.queue[1:]
		worker.current = job
		o.mu.Unlock()
		if err := o.Execute(job); err != nil {
			detail := err.Error()
			if job.driverStarted {
				detail = nativeFailureLabel(err)
			}
			o.config.Logger.Error("room turn failed", "room_id", job.room.ID, "room_agent_id", id, "error", detail)
		}
		job.cancel()
		o.mu.Lock()
		delete(o.registry, job.turn.ID)
		worker.current = nil
		o.mu.Unlock()
	}
}
func (o *TurnRunner) Shutdown(ctx context.Context) error {
	o.mu.Lock()
	o.closed = true
	for _, worker := range o.workers {
		if worker.current != nil {
			// Committing jobs have already exited their driver; join them below.
			_ = worker.current.requestCancel()
		}
		for _, job := range worker.queue {
			_ = job.requestCancel()
		}
	}
	o.mu.Unlock()
	done := make(chan struct{})
	go func() { o.wait.Wait(); close(done) }()
	var deadlineErr error
	select {
	case <-ctx.Done():
		deadlineErr = ctx.Err()
		<-done
	case <-done:
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	failures := []error{}
	for _, err := range o.faults {
		failures = append(failures, err)
	}
	if deadlineErr == nil {
		deadlineErr = ctx.Err()
	}
	return errors.Join(append(failures, deadlineErr)...)
}
func cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
}

func (o *TurnRunner) submit(ctx context.Context, room chatroom.Room, run chatroom.Run, turn chatroom.Turn) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return errors.New("studio is shutting down")
	}
	if o.reserved[turn.AgentID] {
		return chatroom.ErrAgentBusy
	}
	jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	submissionID := turn.SubmissionID
	if submissionID == "" {
		submissionID = turn.MessageID
	}
	job := &roomJob{room: room, run: run, turn: turn, agentID: turn.AgentID, submissionID: submissionID, context: jobCtx, cancel: cancel}
	o.registry[turn.ID] = job
	worker := o.workers[turn.AgentID]
	if worker == nil {
		worker = &roomWorker{}
		o.workers[turn.AgentID] = worker
		o.wait.Add(1)
		go o.work(turn.AgentID, worker)
	}
	worker.queue = append(worker.queue, job)
	return nil
}
