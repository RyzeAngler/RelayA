package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type RoomService struct {
	*TurnRunner
	dispatcher *TurnDispatcher
	hostGate   RoomAgentGate
}

func NewRoomService(config RoomServiceConfig) (*RoomService, error) {
	if config.Runs == nil || config.Files == nil || config.Context == nil || config.Projects == nil || config.Rooms == nil || config.Messages == nil || config.Gate == nil || config.Drivers == nil || config.Git == nil || config.Events == nil || config.Observer == nil || config.Clock == nil || config.Logger == nil {
		return nil, errors.New("room service requires all dependencies")
	}
	if config.WorkspaceLock == nil {
		config.WorkspaceLock = NewWorkspaceLock()
	}
	runner := &TurnRunner{workspaces: config.WorkspaceLock, config: config, workers: map[string]*roomWorker{}, terminals: map[string]int{}, active: map[string]*roomJob{}, registry: map[string]*roomJob{}, reserved: map[string]bool{}, faults: map[string]error{}}
	runner.notices = turnNotices{config.Events, config.Clock}
	dispatcher := &TurnDispatcher{runs: config.Runs, rooms: config.Rooms, pool: runner, notices: runner.notices}
	runner.advance = dispatcher.Advance
	return &RoomService{TurnRunner: runner, dispatcher: dispatcher, hostGate: NewRoomAgentGate()}, nil
}
func (s *RoomService) PostMessage(ctx context.Context, roomID string, request PostMessageRequest) (chatroom.RoomMessage, error) {
	run, err := s.submit(ctx, roomID, request, len(request.AgentIDs) == 0 && !request.MentionAll)
	if err != nil {
		return chatroom.RoomMessage{}, err
	}
	return s.config.Messages.MessageByID(ctx, roomID, run.TriggerMsgID)
}

func (s *RoomService) SubmitRun(ctx context.Context, roomID string, request PostMessageRequest) (chatroom.Run, error) {
	return s.submit(ctx, roomID, request, false)
}
func (s *RoomService) submit(ctx context.Context, roomID string, request PostMessageRequest, note bool) (chatroom.Run, error) {
	var empty chatroom.Run
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return empty, errors.New("studio is shutting down")
	}
	room, err := s.config.Rooms.GetRoom(ctx, roomID)
	if err != nil {
		return empty, err
	}
	if request.SessionID != "" && request.SessionID != room.ActiveSessionID {
		return empty, chatroom.ErrRolloverConflict
	}
	request.SessionID = room.ActiveSessionID
	id, digest, err := directMessageIdentity(roomID, request)
	if err != nil {
		return empty, err
	}
	runID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("run/"+id)).String()
	if request.ClientSubmissionID != "" {
		if previous, found, err := s.replay(ctx, runID, roomID, id, digest); found || err != nil {
			return previous, err
		}
	}
	members, err := s.config.Rooms.ListRoomAgents(ctx, roomID)
	if err != nil {
		return empty, err
	}
	run := chatroom.Run{ID: runID, RoomID: room.ID, SessionID: room.ActiveSessionID, TriggerMsgID: id}
	var spec RunSpec
	if note {
		if strings.TrimSpace(request.ContentMarkdown) == "" {
			return empty, chatroom.ErrInvalidArgument
		}
	} else {
		spec, err = (InputParser{}).Parse(room, members, request)
	}
	if errors.Is(err, ErrHostRequired) {
		release, gateErr := s.hostGate.Acquire(ctx, roomID)
		if gateErr != nil {
			return empty, gateErr
		}
		defer release()
		room, err = s.config.Rooms.GetRoom(ctx, roomID)
		if err != nil {
			return empty, err
		}
		if room.ActiveSessionID != run.SessionID {
			return empty, chatroom.ErrRolloverConflict
		}
		if previous, found, err := s.replay(ctx, runID, roomID, id, digest); found || err != nil {
			return previous, err
		}
		spec, err = s.routeWithHost(ctx, room, members, request, runID)
	}
	if err != nil {
		return empty, err
	}
	run, err = spec.materialize(run, members, request)
	if err != nil {
		return empty, err
	}
	for _, member := range members {
		if slices.ContainsFunc(run.Turns, func(t chatroom.Turn) bool { return t.AgentID == member.ID }) {
			if err = s.validateRecipientsAvailable([]chatroom.RoomAgent{member}); err != nil {
				return empty, err
			}
		}
	}
	msg := chatroom.RoomMessage{ID: id, RoomID: roomID, SenderKind: "user", Status: "completed", ContentMarkdown: request.ContentMarkdown, RequestDigest: digest}
	run, created, err := s.config.Runs.CreateRunAtomic(ctx, msg, run)
	if err != nil {
		return empty, err
	}
	cleanup, cancel := cleanupContext(ctx)
	defer cancel()
	var eventErr error
	if created {
		eventErr = s.config.Events.PublishRoomEvent(cleanup, chatroom.RoomEvent{ID: uuid.NewString(), Type: "run.created", RoomID: roomID, ProjectID: room.ProjectID, SessionID: room.ActiveSessionID, Run: &run, OccurredAt: s.config.Clock.Now().UTC()})
		saved, err := s.config.Messages.MessageByID(cleanup, roomID, id)
		if err == nil {
			err = s.publish(cleanup, "message.created", room.ProjectID, roomID, "", &saved, nil, nil, nil)
		}
		eventErr = errors.Join(eventErr, err)
	}
	return run, errors.Join(eventErr, s.dispatcher.Advance(cleanup, run.ID))
}

func (s *RoomService) replay(ctx context.Context, runID, roomID, messageID, digest string) (chatroom.Run, bool, error) {
	run, err := s.config.Runs.GetRun(ctx, runID)
	if errors.Is(err, chatroom.ErrNotFound) {
		return run, false, nil
	}
	if err != nil {
		return run, false, err
	}
	msg, err := s.config.Messages.MessageByID(ctx, roomID, messageID)
	if err != nil {
		return run, true, err
	}
	if msg.RequestDigest != digest {
		return run, true, chatroom.ErrConflict
	}
	return run, true, s.dispatcher.Advance(ctx, run.ID)
}

func (s *RoomService) ListRuns(ctx context.Context, roomID string) ([]chatroom.Run, error) {
	room, err := s.config.Rooms.GetRoom(ctx, roomID)
	if err != nil {
		return nil, err
	}
	if err := s.config.Runs.RestoreReportedFiles(ctx, roomID, room.ActiveSessionID); err != nil {
		return nil, err
	}
	return s.config.Runs.ListRuns(ctx, roomID, room.ActiveSessionID)
}
func (s *RoomService) Recover(ctx context.Context) error {
	ids, err := s.config.Runs.ReconcileInterruptedTurns(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.dispatcher.Advance(ctx, id); err != nil {
			return fmt.Errorf("resume run %s: %w", id, err)
		}
	}
	return nil
}
