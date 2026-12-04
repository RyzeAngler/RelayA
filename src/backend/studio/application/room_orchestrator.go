package application

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type roomJob struct {
	parked         bool
	planTurn       *planTurn
	context        context.Context
	cancel         context.CancelFunc
	room           chatroom.Room
	project        chatroom.Project
	submissionID   string
	agentID        string
	prompt         string
	terminalMu     sync.Mutex
	terminalCommit bool
	terminalSaved  bool
	mu             sync.Mutex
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
type RoomOrchestrator struct {
	Interactions NativeInteractions
	fileDispatch memberDispatcher
	workspaces   *WorkspaceLock
	config       RoomOrchestratorConfig
	mu           sync.Mutex
	workers      map[string]*roomWorker
	terminals    map[string]int
	active       map[string]*roomJob
	faults       map[string]error
	closed       bool
	wait         sync.WaitGroup
}

func NewRoomOrchestrator(config RoomOrchestratorConfig) (*RoomOrchestrator, error) {
	if config.PlanContext == nil || config.Projects == nil || config.Rooms == nil || config.Messages == nil || config.Gate == nil || config.Drivers == nil || config.Git == nil || config.Events == nil || config.Observer == nil || config.Clock == nil || config.Logger == nil {
		return nil, errors.New("room orchestrator requires all dependencies")
	}
	workspaceLock := config.WorkspaceLock
	if workspaceLock == nil {
		workspaceLock = NewWorkspaceLock()
	}
	return &RoomOrchestrator{workspaces: workspaceLock, config: config, workers: make(map[string]*roomWorker), terminals: make(map[string]int), active: make(map[string]*roomJob), faults: make(map[string]error)}, nil
}
func directMessageIdentity(roomID string, request PostMessageRequest) (string, string, error) {
	if request.ClientSubmissionID == "" {
		return uuid.NewString(), "", nil
	}
	var id, digest string
	if len(request.ClientSubmissionID) > 128 {
		return "", "", fmt.Errorf("%w: submission id too long", chatroom.ErrInvalidArgument)
	}
	id = uuid.NewSHA1(uuid.NameSpaceURL, []byte(roomID+"\x00"+request.ClientSubmissionID)).String()
	// The same logical set of recipients can be serialized in different orders.
	targets := slices.Clone(request.AgentIDs)
	slices.Sort(targets)
	request.AgentIDs = slices.Compact(targets)
	if len(request.AgentIDs) == 0 || request.MentionAll {
		request.AgentIDs = nil
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return "", "", err
	}
	digest = fmt.Sprintf("%x", sha256.Sum256(payload))
	return id, digest, nil
}

func (o *RoomOrchestrator) PostMessage(ctx context.Context, roomID string, request PostMessageRequest) (chatroom.RoomMessage, error) {
	if strings.TrimSpace(request.ContentMarkdown) == "" {
		return chatroom.RoomMessage{}, fmt.Errorf("%w: message content is required", chatroom.ErrInvalidArgument)
	}
	if o.fileDispatch != nil && (request.MentionAll || len(request.AgentIDs) > 0) {
		room, err := o.config.Rooms.GetRoom(ctx, roomID)
		if err != nil {
			return chatroom.RoomMessage{}, err
		}
		if chatroom.IsFileSession(room.ActiveSessionID) {
			agents, err := o.selectAgents(ctx, roomID, request)
			if err != nil {
				return chatroom.RoomMessage{}, err
			}
			if len(agents) > 0 {
				return o.fileDispatch.dispatchMessage(ctx, room, agents, request)
			}
		}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return chatroom.RoomMessage{}, errors.New("room orchestrator is shutting down")
	}
	id, digest, err := directMessageIdentity(roomID, request)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	if request.ClientSubmissionID != "" {
		previous, err := o.config.Messages.MessageByID(ctx, roomID, id)
		if err == nil {
			if previous.RequestDigest != digest {
				return chatroom.RoomMessage{}, fmt.Errorf("%w: submission id already used for another message", chatroom.ErrConflict)
			}
			return previous, nil
		}
		if !errors.Is(err, chatroom.ErrNotFound) {
			return chatroom.RoomMessage{}, err
		}
	}
	room, err := o.config.Rooms.GetRoom(ctx, roomID)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	project, err := o.config.Projects.GetProject(ctx, room.ProjectID)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	agents, err := o.selectAgents(ctx, roomID, request)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	if err := o.validateRecipientsAvailable(agents); err != nil {
		return chatroom.RoomMessage{}, err
	}
	rows := []chatroom.RoomMessage{{
		ID: id, RoomID: roomID, SenderKind: "user", Status: "completed",
		ContentMarkdown: request.ContentMarkdown, RequestDigest: digest,
	}}
	for _, agent := range agents {
		rows = append(rows, chatroom.RoomMessage{
			ID: uuid.NewString(), RoomID: roomID, ReplyToMessageID: id,
			SenderKind: "agent", SenderAgentID: agent.ID, Status: "queued",
		})
	}
	rows, err = o.config.Messages.AppendMessages(ctx, rows)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	submissionID := request.ClientSubmissionID
	if submissionID == "" {
		submissionID = id
	}
	message := rows[0]
	jobs := make([]*roomJob, 0, len(agents))
	for _, reply := range rows[1:] {
		jobCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		jobs = append(jobs, &roomJob{
			context: jobCtx, cancel: cancel, room: room, project: project,
			submissionID: submissionID, agentID: reply.SenderAgentID,
			prompt: message.ContentMarkdown, message: reply,
		})
	}
	if err := o.publish(ctx, "message.created", project.ID, roomID, "", &message, nil, nil, nil); err != nil {
		return message, errors.Join(err, o.discardJobs(ctx, jobs, err))
	}
	for _, job := range jobs {
		snapshot := cloneRoomMessage(job.message)
		if err := o.publish(ctx, "turn.queued", project.ID, roomID, job.agentID, &snapshot, nil, nil, nil); err != nil {
			return message, errors.Join(err, o.discardJobs(ctx, jobs, err))
		}
	}
	for _, job := range jobs {
		o.enqueueLocked(job)
	}

	return message, nil
}
func (o *RoomOrchestrator) discardJobs(ctx context.Context, jobs []*roomJob, cause error) error {
	cleanup, cancel := o.cleanupContext(ctx)
	defer cancel()
	failures := []error{}
	for _, job := range jobs {
		job.cancel()
		job.message.Status = "failed"
		job.message.TraceSteps = append(job.message.TraceSteps, agentruntime.NormalizedStreamEvent{Type: agentruntime.Failed, Error: cause.Error()})
		err := o.saveMessage(cleanup, job, "message.updated", nil)
		if err != nil {
			o.faults[job.message.ID] = err
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
func (o *RoomOrchestrator) selectAgents(ctx context.Context, roomID string, request PostMessageRequest) ([]chatroom.RoomAgent, error) {
	agents, err := o.config.Rooms.ListRoomAgents(ctx, roomID)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool)
	for _, id := range request.AgentIDs {
		wanted[id] = true
	}
	result := []chatroom.RoomAgent{}
	for _, agent := range agents {
		if request.MentionAll || wanted[agent.ID] {
			result = append(result, agent)
			delete(wanted, agent.ID)
		}
	}
	if !request.MentionAll && len(wanted) > 0 {
		return nil, fmt.Errorf("%w: mentioned agent is not in this room", chatroom.ErrInvalidArgument)
	}
	return result, nil
}
func (o *RoomOrchestrator) work(id string, worker *roomWorker) {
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
		if err := o.run(job); err != nil {
			detail := err.Error()
			if job.driverStarted && chatroom.IsFileSession(job.room.ActiveSessionID) {
				detail = nativeFailureLabel(err)
			}
			o.config.Logger.Error("room turn failed", "room_id", job.room.ID, "room_agent_id", id, "error", detail)
		}
		job.cancel()
		o.mu.Lock()
		worker.current = nil
		o.mu.Unlock()
	}
}
func (o *RoomOrchestrator) CancelAgent(ctx context.Context, id string) error {
	if _, err := o.config.Rooms.GetRoomAgent(ctx, id); err != nil {
		return err
	}
	o.mu.Lock()
	var cancelErr error
	worker := o.workers[id]
	if worker != nil {
		if worker.current != nil {
			cancelErr = worker.current.requestCancel()
		}
		for _, job := range worker.queue {
			cancelErr = errors.Join(cancelErr, job.requestCancel())
		}
	}
	o.mu.Unlock()
	return cancelErr
}
func (o *RoomOrchestrator) CancelRoom(ctx context.Context, id string) error {
	agents, err := o.config.Rooms.ListRoomAgents(ctx, id)
	if err != nil {
		return err
	}
	var cancelErr error
	for _, agent := range agents {
		cancelErr = errors.Join(cancelErr, o.CancelAgent(ctx, agent.ID))
	}
	return cancelErr
}
func (o *RoomOrchestrator) Shutdown(ctx context.Context) error {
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
func (o *RoomOrchestrator) cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}
