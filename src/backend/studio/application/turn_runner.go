package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

var errForeignReceipt = errors.New("provider cannot emit studio-owned context sync receipts")

func (o *TurnRunner) Execute(job *roomJob) (result error) {
	room := job.room
	var err error
	job.project, err = o.config.Projects.GetProject(job.context, room.ProjectID)
	if err != nil {
		return o.finish(job, chatroom.RoomAgent{}, false, err)
	}
	job.message, err = o.config.Messages.MessageByID(job.context, room.ID, job.turn.MessageID)
	if err != nil {
		return o.finish(job, chatroom.RoomAgent{}, false, err)
	}
	job.loadedMessage = true

	if err := job.context.Err(); err != nil {
		return o.finish(job, chatroom.RoomAgent{}, false, err)
	}
	release, err := o.config.Gate.Acquire(job.context, job.agentID)
	if err != nil {
		return o.finish(job, chatroom.RoomAgent{}, false, err)
	}
	defer release()
	turn, err := o.config.Runs.StartTurn(job.context, job.turn.ID)
	if err != nil {
		if errors.Is(err, chatroom.ErrConflict) {
			// Cancellation can commit after claim and before the worker is registered.
			if terminal, lookupErr := o.isTerminal(job.context, job.run.ID, job.turn.ID); lookupErr != nil {
				return errors.Join(err, lookupErr)
			} else if terminal {
				return nil
			}
		}
		return o.finish(job, chatroom.RoomAgent{}, false, err)
	}

	if err = o.notices.updated(job.context, room, job.run, turn); err != nil {
		return o.finish(job, chatroom.RoomAgent{}, false, err)
	}
	agent, err := o.config.Rooms.GetRoomAgent(job.context, job.agentID)
	if err != nil {
		return o.finish(job, agent, false, err)
	}
	unlockWorkspace, err := o.workspaces.AcquireChat(job.context, job.project.RootPath)
	if err != nil {
		return o.finish(job, agent, false, err)
	}
	defer unlockWorkspace()
	releaseFiles, err := o.writers.acquire(job.context, o.config.Files, job.project.RootPath, job.run.SessionID)
	if err != nil {
		return o.finish(job, agent, false, err)
	}
	defer func() { result = errors.Join(result, releaseFiles()) }()
	if err = o.beginDelivery(job, agent); err != nil {
		return o.finish(job, agent, false, err)
	}
	first := agent.ProviderSessionID == "" || agent.ProviderSessionID != agent.ProtocolSessionID
	job.prompt = composeMemberTask(job.run, job.turn, agent, first)
	if first {
		prompt, err := o.config.Context.Compose(job.context, job.project.ID, agent)
		if err != nil {
			return o.finish(job, agent, false, err)
		}
		job.prompt = prompt + job.prompt
	}
	job.message.Status = "streaming"
	if err := o.saveMessage(job.context, job, "message.updated", nil); err != nil {
		return o.finish(job, agent, false, err)
	}
	agent.TurnStatus, agent.LastError = "running", ""
	if err := o.saveAgent(job.context, job, agent); err != nil {
		return o.finish(job, agent, false, err)
	}
	driver, err := o.config.Drivers.Lookup(agent.AgentType)
	if err != nil {
		return o.finish(job, agent, false, err)
	}
	if _, err := o.config.Git.Snapshot(job.context, job.project.RootPath); err != nil && !errors.Is(err, chatroom.ErrNotGitRepository) {
		return o.finish(job, agent, false, err)
	}
	if adapter, ok := driver.(StudioAdapter); ok {
		if _, err := adapter.PrepareProject(job.context, job.project.RootPath); err != nil {
			return o.finish(job, agent, false, err)
		}
	} else if o.config.Registrar != nil {
		if _, err := registerProject(job.context, o.config.Registrar, agent.AgentType, job.project.RootPath); err != nil {
			return o.finish(job, agent, false, err)
		}
	}
	stopStream := o.startStreamFlusher(job)
	o.mu.Lock()
	o.active[agent.ID] = job
	o.mu.Unlock()

	completed, err := o.runNative(job, &agent, driver)
	job.nativeError = err != nil
	o.mu.Lock()
	delete(o.active, agent.ID)
	o.mu.Unlock()
	err = errors.Join(err, stopStream())
	if err == nil && agent.ProviderSessionID == "" {
		err = errors.New("provider completed without a persistent native session identity")
	}
	if err == nil && !completed {
		err = agentruntime.ErrUnconfirmed
	}
	return o.finish(job, agent, completed, err)
}

func (o *TurnRunner) runNative(job *roomJob, agent *chatroom.RoomAgent, driver StudioDriver) (bool, error) {
	completed := false
	var terminalErr error
	job.driverStarted = true
	request := agentruntime.TurnRequest{SubmissionID: job.submissionID, RoomAgentID: agent.ID, WorkingDir: job.project.RootPath, Prompt: job.prompt,
		ProviderSessionID: agent.ProviderSessionID, Model: agent.ModelName,
		ReasoningEffort: agent.ReasoningEffort, FastMode: agent.FastMode}
	request.Interact = o.Interactions.Request(job.room.ID, agent.ID)
	err := driver.RunTurn(job.context, request, func(event agentruntime.NormalizedStreamEvent) error {
		if err := o.consume(job, agent, event); err != nil {
			return err
		}
		if event.Type == agentruntime.Completed {
			completed = true
			job.finalText = event.FinalText
		}
		if event.Type == agentruntime.Failed {
			terminalErr = fmt.Errorf("provider failed: %s", event.Error)
		}
		switch event.Type {
		case agentruntime.Cancelled:
			terminalErr = context.Canceled
		case agentruntime.Unconfirmed:
			terminalErr = agentruntime.ErrUnconfirmed
		case agentruntime.Interrupted:
			terminalErr = agentruntime.ErrInterrupted
		case agentruntime.LimitReached:
			terminalErr = agentruntime.ErrLimitReached
		}
		return nil
	})
	if err == nil {
		err = terminalErr
	}
	return completed, err
}

func (o *TurnRunner) consume(job *roomJob, agent *chatroom.RoomAgent, event agentruntime.NormalizedStreamEvent) error {
	if event.Type == agentruntime.ContextSynced {
		return errForeignReceipt
	}
	if err := o.captureSession(job, agent, event); err != nil {
		return err
	}
	files := []string{}
	for _, file := range event.TouchedFiles {
		canonical, err := o.config.Git.CanonicalPath(job.project.RootPath, file)
		if err != nil {
			return err
		}
		if canonical == "" {
			continue
		}
		files = append(files, canonical)
	}
	event.TouchedFiles = files
	job.observationSeq++
	sequence := job.observationSeq
	executionID := job.turn.MessageID
	err := job.useStream(func() error { return o.recordStream(job, event, files) })
	if err != nil {
		return err
	}

	observation := TurnObservation{ProjectID: job.project.ID, RoomID: job.room.ID, RoomAgentID: agent.ID, ExecutionID: executionID, ProviderSessionID: agent.ProviderSessionID, AgentType: agent.AgentType, Model: agent.ModelName, Event: event, Sequence: sequence}
	if err := o.config.Observer.Observe(job.context, observation); err != nil {
		o.config.Logger.Error("turn telemetry collection failed", "room_agent_id", agent.ID, "error", err)
		detail := agentruntime.NormalizedStreamEvent{Type: agentruntime.RawUsage, Error: err.Error()}
		if eventErr := o.publish(job.context, "telemetry.error", job.project.ID, job.room.ID, agent.ID, nil, nil, nil, &detail); eventErr != nil {
			o.config.Logger.Error("publish telemetry diagnostic failed", "error", eventErr)
		}
	}
	if len(files) > 0 {
		return o.detectConflicts(job)
	}
	return nil
}

func (o *TurnRunner) finish(job *roomJob, agent chatroom.RoomAgent, completed bool, cause error) error {
	if job.context.Err() != nil {
		cause = errors.Join(cause, job.context.Err())
	}
	flushText(job)
	if completed && cause == nil && job.finalText != "" {
		job.message.ContentMarkdown = job.finalText
	}
	if job.driverStarted {
		snapshotCtx, cancel := cleanupContext(job.context)
		snapshot, err := o.config.Git.Snapshot(snapshotCtx, job.project.RootPath)
		switch {
		case err == nil:
			job.message.GitDiffStat = "项目全局 Git 快照（归属未确认）\n" + snapshot.DiffStat
		case errors.Is(snapshotCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
			o.config.Logger.Warn("final git snapshot timed out", "turn_id", job.turn.ID, "error", err)
		case !errors.Is(err, chatroom.ErrNotGitRepository):
			cause = errors.Join(cause, err)
		}
		cancel()
	}
	if err := job.beginTerminalCommit(); err != nil && !errors.Is(cause, err) {
		cause = errors.Join(cause, err)
	}
	var deliveries []chatroom.DeliveryRef
	if completed && cause == nil {
		deliveryCtx, cancel := cleanupContext(job.context)
		deliveries, cause = o.finishDelivery(deliveryCtx, job, agent)
		if errors.Is(cause, context.DeadlineExceeded) {
			o.config.Logger.Warn("finish delivery timed out", "turn_id", job.turn.ID, "error", cause)
			cause = nil
		}
		cancel()
	}
	var persistErr error
	if agent.ID != "" {
		if completed && cause == nil {
			agent.ProtocolSessionID = agent.ProviderSessionID
		}
		agent.TurnStatus, agent.ActivePID, agent.LastError = "idle", 0, ""
		if cause != nil && !onlyCancellation(cause) {
			agent.TurnStatus, agent.LastError = "error", cause.Error()
			if job.nativeError {
				agent.LastError = nativeFailureLabel(cause)
			}
		}
		agent.UpdatedAt = o.config.Clock.Now().UTC()
		agentCtx, cancel := cleanupContext(job.context)
		persistErr = o.config.Rooms.UpdateRoomAgent(agentCtx, agent)
		cancel()
	}
	cause = errors.Join(cause, persistErr)
	setTerminalMessage(job, completed, cause)
	var reply *chatroom.RoomMessage
	if job.loadedMessage {
		reply = &job.message
	}
	// Inspection and member metadata writes may exhaust their deadline. The
	// authoritative transition always gets its own bounded persistence window.
	termCtx, finishCancel := cleanupContext(job.context)
	defer finishCancel()
	terminalErr := o.commitTurn(termCtx, job, chatroom.TurnStatus(job.message.Status), cause, deliveries, reply)
	o.rememberFault(job.turn.ID, errors.Join(persistErr, terminalErr))
	return errors.Join(cause, terminalErr)
}
func nativeFailureLabel(err error) string {
	for _, expected := range []error{errForeignReceipt, agentruntime.ErrAwaitingInput, agentruntime.ErrUnconfirmed, agentruntime.ErrInterrupted, agentruntime.ErrLimitReached, context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, expected) {
			return expected.Error()
		}
	}
	return "CLI 执行失败，详见本轮实时执行记录"
}

func setTerminalMessage(job *roomJob, completed bool, cause error) {
	job.message.Status = "completed"
	if cause != nil || !completed {
		job.message.Status = "failed"
	}
	if onlyCancellation(cause) {
		job.message.Status = "cancelled"
	}
	if cause != nil {
		eventType := agentruntime.Failed
		switch {
		case job.message.Status == "cancelled":
			eventType = agentruntime.Cancelled
		case errors.Is(cause, agentruntime.ErrUnconfirmed):
			eventType = agentruntime.Unconfirmed
		case errors.Is(cause, agentruntime.ErrAwaitingInput):
			eventType = agentruntime.WaitingForInput
		case errors.Is(cause, agentruntime.ErrLimitReached):
			eventType = agentruntime.LimitReached
		case errors.Is(cause, agentruntime.ErrInterrupted):
			eventType = agentruntime.Interrupted
		}
		steps := job.message.TraceSteps
		if len(steps) == 0 || steps[len(steps)-1].Type != eventType || steps[len(steps)-1].Error != cause.Error() {
			job.message.TraceSteps = append(steps, agentruntime.NormalizedStreamEvent{Type: eventType, Error: cause.Error()})
		}
	}
}

func mergeStrings(left, right []string) []string {
	seen := make(map[string]bool)
	out := []string{}
	for _, value := range append(append([]string(nil), left...), right...) {
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out
}

func (o *TurnRunner) detectConflicts(current *roomJob) error {
	o.mu.Lock()
	jobs := []*roomJob{}
	for _, job := range o.active {
		if job.project.ID == current.project.ID {
			jobs = append(jobs, job)
		}
	}
	o.mu.Unlock()
	touches := []chatroom.ActiveFileTouch{}
	for _, job := range jobs {
		err := job.useStream(func() error {
			touches = append(touches, chatroom.ActiveFileTouch{RoomAgentID: job.agentID, MessageID: job.turn.MessageID, Files: append([]string(nil), job.message.TouchedFiles...)})
			return nil
		})
		if err != nil {
			return err
		}
	}
	for _, alert := range chatroom.DetectFileConflicts(touches) {
		alert.DetectedAt = o.config.Clock.Now().UTC()
		for _, job := range jobs {
			if !contains(alert.RoomAgentIDs, job.agentID) {
				continue
			}
			err := job.useStream(func() error {
				if job.message.ConflictAlert == nil {
					snapshot := alert
					job.message.ConflictAlert = &snapshot
				} else {
					job.message.ConflictAlert.Files = mergeStrings(job.message.ConflictAlert.Files, alert.Files)
					job.message.ConflictAlert.RoomAgentIDs = mergeStrings(job.message.ConflictAlert.RoomAgentIDs, alert.RoomAgentIDs)
					job.message.ConflictAlert.MessageIDs = mergeStrings(job.message.ConflictAlert.MessageIDs, alert.MessageIDs)
				}
				return o.saveMessage(current.context, job, "message.updated", nil)
			})
			if err != nil {
				return err
			}
		}
		if err := o.publish(current.context, "conflict.detected", current.project.ID, current.room.ID, current.agentID, nil, nil, &alert, nil); err != nil {
			return err
		}
	}
	return nil
}
func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
