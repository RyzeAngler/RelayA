package chatrepos_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type summaryFunc func(context.Context, application.SummaryRequest) (string, error)

func (f summaryFunc) GenerateSummary(ctx context.Context, request application.SummaryRequest) (string, error) {
	return f(ctx, request)
}

func configureNativeAgent(t *testing.T, f *fixture) chatroom.RoomAgent {
	t.Helper()
	agent := f.agent
	agent.ProviderSessionID = "fixed-native-session"
	agent.LastSyncedSeq = 23
	agent.ContextOccupancyStatus = "exact"
	agent.LastContextTokens = 12345
	agent.LastCumulativeInputTokens = 2000
	must(t, f.rooms.UpdateRoomAgent(t.Context(), agent))
	agent, err := f.rooms.GetRoomAgent(t.Context(), agent.ID)
	must(t, err)
	return agent
}

func appendHistory(t *testing.T, f *fixture, count int) {
	t.Helper()
	for index := range count {
		_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: fmt.Sprintf("history-%03d", index+1)})
		must(t, err)
	}
}

func rolloverService(t *testing.T, f *fixture, summary application.SummaryGenerator) *application.SessionRolloverService {
	t.Helper()
	service, err := application.NewSessionRolloverService(f.rollovers, f.projects, f.consensus, summary, application.NewRoomAgentGate())
	must(t, err)
	return service
}

func TestNewSessionFreezes100AndPreservesConcurrent101And102(t *testing.T) {
	f := newFixture(t)
	appendHistory(t, f, 100)
	original := configureNativeAgent(t, f)
	entered, release := make(chan application.SummaryRequest, 1), make(chan struct{})
	service := rolloverService(t, f, summaryFunc(func(ctx context.Context, request application.SummaryRequest) (string, error) {
		entered <- request
		select {
		case <-release:
			return "HANDOFF_THROUGH_100", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type outcome struct {
		result application.SessionRolloverResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() { result, err := service.Start(ctx, f.agent.ID); done <- outcome{result, err} }()
	request := <-entered
	if request.CutoffSeq != 100 || len(request.Messages) != 100 {
		t.Fatalf("summary snapshot = cutoff %d, messages %d", request.CutoffSeq, len(request.Messages))
	}
	for _, body := range []string{"NEW_101", "NEW_102"} {
		_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: body})
		must(t, err)
	}
	close(release)
	result := <-done
	must(t, result.err)
	if result.result.Agent.LastSyncedSeq != 100 || result.result.Agent.ProviderSessionID != "" || result.result.Agent.ContextOccupancyStatus != "unknown" || result.result.Agent.LastContextTokens != 0 {
		t.Fatalf("new session state = %+v", result.result.Agent)
	}
	checkpoint, err := f.rollovers.GetCheckpoint(t.Context(), result.result.Checkpoint.ID)
	must(t, err)
	if checkpoint.PreviousSessionID != original.ProviderSessionID || checkpoint.CoveredThroughSeq != 100 {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
	delta, err := f.messages.MessagesAfter(t.Context(), f.room.ID, result.result.Agent.LastSyncedSeq)
	must(t, err)
	if len(delta) != 2 || delta[0].Seq != 101 || delta[1].Seq != 102 {
		t.Fatalf("history rehydrated or concurrent messages lost: %+v", delta)
	}
	_, err = f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "goal", Title: "pinned", Content: "PINNED_GUIDANCE", Pinned: true})
	must(t, err)
	_, err = f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "goal", Title: "other", Content: "SKIP_UNPINNED"})
	must(t, err)
	composer, err := application.NewPlanContextComposer(f.consensus, f.rollovers)
	must(t, err)
	prompt, err := composer.Compose(t.Context(), f.project.ID, result.result.Agent)
	must(t, err)
	if checkpoint.SummaryFile == "" || checkpoint.SummaryMarkdown != "HANDOFF_THROUGH_100" {
		t.Fatal("missing file-backed checkpoint")
	}
	for _, required := range []string{checkpoint.SummaryFile, "PINNED_GUIDANCE"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("missing %s in plan context %q", required, prompt)
		}
	}
	for _, excluded := range []string{"HANDOFF_THROUGH_100", "NEW_101", "NEW_102", "history-001", "history-100", "SKIP_UNPINNED"} {
		if strings.Contains(prompt, excluded) {
			t.Fatalf("unexpected %s in plan context %q", excluded, prompt)
		}
	}

}

func TestNewSessionSummaryFailureOrCancellationLeavesOriginalUntouched(t *testing.T) {
	for _, kind := range []string{"failure", "cancelled", "empty"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			appendHistory(t, f, 30)
			original := configureNativeAgent(t, f)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			generator := summaryFunc(func(ctx context.Context, _ application.SummaryRequest) (string, error) {
				switch kind {
				case "failure":
					return "", errors.New("model unavailable")
				case "cancelled":
					cancel()
					<-ctx.Done()
					return "", ctx.Err()
				default:
					return "   ", nil
				}
			})
			_, err := rolloverService(t, f, generator).Start(ctx, f.agent.ID)
			if !errors.Is(err, chatroom.ErrSummaryFailed) {
				t.Fatalf("expected NEW_SESSION_SUMMARY_FAILED, got %v", err)
			}
			got, err := f.rooms.GetRoomAgent(t.Context(), f.agent.ID)
			must(t, err)
			if !reflect.DeepEqual(got, original) {
				t.Fatalf("failure changed native ID/cursor/context: before %+v after %+v", original, got)
			}
			var count int
			must(t, f.db.QueryRow("SELECT count(*) FROM agent_rollover_checkpoints").Scan(&count))
			if count != 0 {
				t.Fatal("failed summary created a checkpoint")
			}
		})
	}
}

func TestRolloverCASRejectsChangedAgentAndInsertionFailureRollsBack(t *testing.T) {
	f := newFixture(t)
	appendHistory(t, f, 30)
	original := configureNativeAgent(t, f)
	snapshot, err := f.rollovers.SnapshotRollover(t.Context(), f.agent.ID)
	must(t, err)
	checkpoint := chatroom.RolloverCheckpoint{ID: "checkpoint", RoomAgentID: f.agent.ID, PreviousSessionID: original.ProviderSessionID, CoveredThroughSeq: snapshot.CutoffSeq, SummaryMarkdown: "summary", CreatedAt: time.Now().UTC()}
	changed := original
	changed.ProviderSessionID = "another-native-session"
	must(t, f.rooms.UpdateRoomAgent(t.Context(), changed))
	err = f.rollovers.CommitRollover(t.Context(), snapshot, checkpoint)
	if !errors.Is(err, chatroom.ErrRolloverConflict) {
		t.Fatalf("stale snapshot overwrote changed agent: %v", err)
	}
	got, err := f.rooms.GetRoomAgent(t.Context(), f.agent.ID)
	must(t, err)
	if got.ProviderSessionID != changed.ProviderSessionID {
		t.Fatal("CAS changed native session")
	}
	snapshot, err = f.rollovers.SnapshotRollover(t.Context(), f.agent.ID)
	must(t, err)
	checkpoint.PreviousSessionID = snapshot.Agent.ProviderSessionID
	_, err = f.db.Exec(`INSERT INTO agent_rollover_checkpoints(id,room_agent_id,previous_session_id,covered_through_seq,summary_markdown,created_at) VALUES(?,?,?,?,?,?)`, checkpoint.ID, f.agent.ID, "archived", 1, "existing", time.Now().UTC().Format(time.RFC3339Nano))
	must(t, err)
	err = f.rollovers.CommitRollover(t.Context(), snapshot, checkpoint)
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("duplicate checkpoint insertion = %v", err)
	}
	after, err := f.rooms.GetRoomAgent(t.Context(), f.agent.ID)
	must(t, err)
	if !reflect.DeepEqual(snapshot.Agent, after) {
		t.Fatalf("failed atomic insert partially reset agent: %+v", after)
	}
}
