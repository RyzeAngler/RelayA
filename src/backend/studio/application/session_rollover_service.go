package application

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type SessionRolloverService struct {
	rollovers RolloverStore
	projects  ProjectStore
	consensus ConsensusStore
	summary   SummaryGenerator
	gate      RoomAgentGate
}

type SessionRolloverResult struct {
	Agent      chatroom.RoomAgent          `json:"agent"`
	Checkpoint chatroom.RolloverCheckpoint `json:"checkpoint"`
}

func NewSessionRolloverService(rollovers RolloverStore, projects ProjectStore, consensus ConsensusStore, summary SummaryGenerator, gate RoomAgentGate) (*SessionRolloverService, error) {
	if rollovers == nil || projects == nil || consensus == nil || summary == nil || gate == nil {
		return nil, errors.New("new session requires rollover, project, consensus, summary and agent gate dependencies")
	}
	return &SessionRolloverService{rollovers: rollovers, projects: projects, consensus: consensus, summary: summary, gate: gate}, nil
}

// Start holds only the shared per-agent gate during summary generation. Other
// agents and message writers remain free to commit newer room sequence numbers.
func (s *SessionRolloverService) Start(ctx context.Context, agentID string) (SessionRolloverResult, error) {
	var result SessionRolloverResult
	release, err := s.gate.Acquire(ctx, agentID)
	if err != nil {
		return result, err
	}
	defer release()
	snapshot, err := s.rollovers.SnapshotRollover(ctx, agentID)
	if err != nil {
		return result, err
	}
	project, err := s.projects.GetProject(ctx, snapshot.Room.ProjectID)
	if err != nil {
		return result, err
	}
	consensus, err := s.consensus.ListConsensus(ctx, project.ID)
	if err != nil {
		return result, err
	}
	summary, err := s.summary.GenerateSummary(ctx, SummaryRequest{Agent: snapshot.Agent, Project: project, Room: snapshot.Room,
		Messages: snapshot.Messages, Consensus: consensus, CutoffSeq: snapshot.CutoffSeq})
	if err != nil {
		return result, fmt.Errorf("%w: %w", chatroom.ErrSummaryFailed, err)
	}
	if strings.TrimSpace(summary) == "" {
		return result, fmt.Errorf("%w: generated summary is empty", chatroom.ErrSummaryFailed)
	}
	if err := ctx.Err(); err != nil {
		return result, fmt.Errorf("%w: %w", chatroom.ErrSummaryFailed, err)
	}
	checkpoint := chatroom.RolloverCheckpoint{ID: uuid.NewString(), RoomAgentID: agentID, PreviousSessionID: snapshot.Agent.ProviderSessionID,
		CoveredThroughSeq: snapshot.CutoffSeq, SummaryMarkdown: summary, CreatedAt: time.Now().UTC()}
	if err := s.rollovers.CommitRollover(ctx, snapshot, checkpoint); err != nil {
		return result, err
	}
	agent := snapshot.Agent
	agent.ProviderSessionID, agent.ProtocolSessionID, agent.ActiveCheckpointID = "", "", checkpoint.ID
	agent.LastSyncedSeq, agent.UpdatedAt = snapshot.CutoffSeq, checkpoint.CreatedAt
	agent.TurnStatus, agent.ContextOccupancyStatus, agent.LastError = "idle", "unknown", ""
	agent.ActivePID, agent.LastContextTokens = 0, 0
	agent.LastCumulativeInputTokens, agent.LastCumulativeOutputTokens = 0, 0
	return SessionRolloverResult{Agent: agent, Checkpoint: checkpoint}, nil
}

// ResetRoomSession starts a new logical conversation for every member. A
// per-agent NewSession checkpoint only rotates one provider conversation.
func (s *WorkspaceService) ResetRoomSession(ctx context.Context, roomID, sessionID string) (chatroom.Room, error) {
	var room chatroom.Room
	if sessionID == "" {
		return room, fmt.Errorf("%w: session_id is required", chatroom.ErrInvalidArgument)
	}
	lock, err := s.roomLifecycle(ctx, roomID)
	if err != nil {
		return room, err
	}
	if !lock.TryAcquire(math.MaxInt64) {
		return room, chatroom.ErrAgentBusy
	}
	defer lock.Release(math.MaxInt64)
	members, err := s.ListRoomAgents(ctx, roomID)
	if err != nil {
		return room, err
	}
	ids := make([]string, 0, len(members))
	for _, member := range members {
		ids = append(ids, member.ID)
	}
	err = s.turns.WithIdleAgents(ctx, ids, func() error {
		var resetErr error
		room, resetErr = s.RoomStore.ResetRoomSession(ctx, roomID, sessionID)
		return resetErr
	})
	if err != nil {
		return room, err
	}
	err = s.events.PublishRoomEvent(ctx, chatroom.RoomEvent{ID: uuid.NewString(), Type: "room.session.reset", RoomID: roomID, ProjectID: room.ProjectID, OccurredAt: time.Now().UTC()})
	return room, err
}
