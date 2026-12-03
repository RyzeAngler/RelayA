package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type NewSessionService struct {
	rollovers RolloverStore
	projects  ProjectStore
	consensus ConsensusStore
	summary   SummaryGenerator
	gate      RoomAgentGate
}

type NewSessionResult struct {
	Agent      chatroom.RoomAgent          `json:"agent"`
	Checkpoint chatroom.RolloverCheckpoint `json:"checkpoint"`
}

func NewNewSessionService(rollovers RolloverStore, projects ProjectStore, consensus ConsensusStore, summary SummaryGenerator, gate RoomAgentGate) (*NewSessionService, error) {
	if rollovers == nil || projects == nil || consensus == nil || summary == nil || gate == nil {
		return nil, errors.New("new session requires rollover, project, consensus, summary and agent gate dependencies")
	}
	return &NewSessionService{rollovers: rollovers, projects: projects, consensus: consensus, summary: summary, gate: gate}, nil
}

// Start holds only the shared per-agent gate during summary generation. Other
// agents and message writers remain free to commit newer room sequence numbers.
func (s *NewSessionService) Start(ctx context.Context, agentID string) (NewSessionResult, error) {
	var result NewSessionResult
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
	agent.ProviderSessionID, agent.ActiveCheckpointID = "", checkpoint.ID
	agent.LastSyncedSeq, agent.UpdatedAt = snapshot.CutoffSeq, checkpoint.CreatedAt
	agent.TurnStatus, agent.ContextOccupancyStatus, agent.LastError = "idle", "unknown", ""
	agent.ActivePID, agent.LastContextTokens = 0, 0
	agent.LastCumulativeInputTokens, agent.LastCumulativeOutputTokens = 0, 0
	return NewSessionResult{Agent: agent, Checkpoint: checkpoint}, nil
}
