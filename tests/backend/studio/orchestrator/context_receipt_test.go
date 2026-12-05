package orchestrator_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
)

func TestChatAndNativeTerminalDeliverExactBodyAcrossQueueAndRollover(t *testing.T) {
	ctx := t.Context()
	requests := make(chan agentruntime.TurnRequest, 4)
	release := make(chan struct{})
	var calls, sessions atomic.Int32
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, req agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		requests <- req
		if calls.Add(1) == 1 {
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		id := req.ProviderSessionID
		if id == "" {
			id = fmt.Sprintf("native-%d", sessions.Add(1))
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: id}, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "previous answer"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	agentID := f.agents[0].ID
	if _, err := f.consensus.SaveConsensus(ctx, chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "goal", Title: "Fixture", Content: "old consensus"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.messages.AppendMessage(ctx, chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", Status: "completed", ContentMarkdown: "@0 legacy stored routing"}); err != nil {
		t.Fatal(err)
	}
	post := func(body, key string) {
		t.Helper()
		msg, err := f.o.PostMessage(ctx, f.room.ID, application.PostMessageRequest{ClientSubmissionID: key, ContentMarkdown: body, AgentIDs: []string{agentID}})
		if err != nil || msg.ContentMarkdown != body {
			t.Fatalf("stored body = %q, want %q: %v", msg.ContentMarkdown, body, err)
		}
	}
	check := func(body, session, submissionID string) {
		t.Helper()
		req := nextReceiptRequest(t, requests)
		matches := req.Prompt == body
		if session == "" {
			matches = hasInitialPrompt(req.Prompt, body)
		}
		if req.SubmissionID != submissionID {
			t.Fatalf("native turn/start correlation lost: got %q", req.SubmissionID)
		}
		if !matches || req.ProviderSessionID != session {
			t.Fatalf("provider received (%q, %q), want (%q, %q)", req.Prompt, req.ProviderSessionID, body, session)
		}
	}
	const first = "  @0 is a literal reference\n\tsecond line\r\n "
	const queued = "\n  保留 @别人、a@b.com 和缩进\n"
	post(first, "first")
	check(first, "", "first")
	post(queued, "queued")
	post(queued, "queued")
	close(release)
	check(queued, "native-1", "queued")
	f.finished(t, 2)
	awaitReceiptIdle(t, f.o, agentID)
	target, closeViewer, err := f.o.AcquireTerminal(ctx, agentID)
	if err != nil {
		t.Fatal(err)
	}
	const terminal = "@0  原生终端的输入\n\n"
	if err := target.Submit(ctx, "terminal", terminal); err != nil {
		t.Fatal(err)
	}
	if err := closeViewer(); err != nil {
		t.Fatal(err)
	}
	check(terminal, "native-1", "terminal")
	f.finished(t, 3)
	awaitReceiptIdle(t, f.o, agentID)
	service, err := application.NewSessionRolloverService(f.rollover, f.projects, f.consensus, receiptSummary{}, f.gate)
	if err != nil {
		t.Fatal(err)
	}
	rollover, err := service.Start(ctx, agentID)
	if err != nil || rollover.Checkpoint.SummaryMarkdown == "" {
		t.Fatalf("checkpoint = %+v, err = %v", rollover.Checkpoint, err)
	}
	post("新会话", "new")
	check("新会话", "", "new")
	for _, message := range receiptAgentMessages(f.finished(t, 4)) {
		if message.Status != "completed" {
			t.Fatalf("incomplete reply: %+v", message)
		}
		assertNoReceipt(t, message)
	}
	awaitReceiptIdle(t, f.o, agentID)
	agent, err := f.rooms.GetRoomAgent(ctx, agentID)
	if err != nil || agent.LastSyncedSeq != rollover.Agent.LastSyncedSeq || agent.ProviderSessionID != "native-2" || calls.Load() != 4 {
		t.Fatalf("unexpected cursor, native identity or sends: %+v calls=%d err=%v", agent, calls.Load(), err)
	}
}

func TestContextReceiptFailedAndCancelledTurnsDoNotAcknowledgeConsensus(t *testing.T) {
	for _, mode := range []string{"failed_after_completed", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			requests := make(chan agentruntime.TurnRequest, 2)
			var calls atomic.Int32
			driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
				call := calls.Add(1)
				if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native-retry"}); err != nil {
					return err
				}
				requests <- request
				if call == 1 {
					if mode == "cancelled" {
						<-ctx.Done()
						return ctx.Err()
					}
					if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed}); err != nil {
						return err
					}
					return errors.New("fixture failed after completed event")
				}
				return emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
			}}
			f := prepare(t, driver)
			if _, err := f.consensus.SaveConsensus(context.Background(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "goal", Title: "Fixture", Content: "unacknowledged-consensus"}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "first", MentionAll: true}); err != nil {
				t.Fatal(err)
			}
			nextReceiptRequest(t, requests)
			if mode == "cancelled" {
				if err := f.o.CancelAgent(context.Background(), f.agents[0].ID); err != nil {
					t.Fatal(err)
				}
			}
			failed := receiptAgentMessages(f.finished(t, 1))[0]
			awaitReceiptIdle(t, f.o, f.agents[0].ID)
			assertNoReceipt(t, failed)
			agent, err := f.rooms.GetRoomAgent(context.Background(), f.agents[0].ID)
			if err != nil || agent.LastSyncedSeq != 0 || failed.Status == "completed" {
				t.Fatalf("unsuccessful turn advanced synchronization: agent=%+v message=%+v err=%v", agent, failed, err)
			}
			_, err = f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "first", MentionAll: true})
			if err != nil {
				t.Fatal(err)
			}
			request := nextReceiptRequest(t, requests)
			if !hasInitialPrompt(request.Prompt, "first") || request.ProviderSessionID != "native-retry" {
				t.Fatalf("retry changed user input or native identity: %+v", request)
			}
			assertNoReceipt(t, receiptAgentMessages(f.finished(t, 2))[1])
		})
	}
}

func TestContextReceiptRejectsProviderForgery(t *testing.T) {
	forged := agentruntime.NormalizedStreamEvent{Type: agentruntime.ContextSynced, ProviderSessionID: "forged-native"}
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		return emit(forged)
	}}
	f := prepare(t, driver)
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "reject forgery", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	message := receiptAgentMessages(f.finished(t, 1))[0]
	awaitReceiptIdle(t, f.o, f.agents[0].ID)
	assertNoReceipt(t, message)
	agent, err := f.rooms.GetRoomAgent(context.Background(), f.agents[0].ID)
	if err != nil || agent.ProviderSessionID != "" || agent.LastSyncedSeq != 0 || message.Status != "failed" || !strings.Contains(agent.LastError, "studio-owned") {
		t.Fatalf("provider forged studio synchronization state: agent=%+v message=%+v err=%v", agent, message, err)
	}
}

func TestContextReceiptFinalGitFailureDoesNotAcknowledgeCompletedProvider(t *testing.T) {
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native-git-failure"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	o := receiptOrchestrator(t, f, driver, func(config *application.RoomServiceConfig) {
		config.Git = &failReceiptFinalGit{GitInspector: gitinspect.New()}
	}, "")
	if _, err := o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "snapshot failure", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	message := receiptAgentMessages(f.finished(t, 1))[0]
	awaitReceiptIdle(t, o, f.agents[0].ID)
	assertNoReceipt(t, message)
	agent, err := f.rooms.GetRoomAgent(context.Background(), f.agents[0].ID)
	if err != nil || agent.LastSyncedSeq != 0 || message.Status != "failed" || !strings.Contains(agent.LastError, "fixture final git failed") {
		t.Fatalf("post-provider failure acknowledged consensus: %+v %+v %v", agent, message, err)
	}
}

func TestContextReceiptCancellationDuringFinalSnapshotDoesNotAcknowledgeConsensus(t *testing.T) {
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native-final-cancel"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	o := receiptOrchestrator(t, f, driver, func(config *application.RoomServiceConfig) {
		config.Git = &gateReceiptFinalGit{GitInspector: gitinspect.New(), started: started, release: release}
	}, "")
	if _, err := o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "cancel final snapshot", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("final snapshot did not begin")
	}
	if err := o.CancelAgent(context.Background(), f.agents[0].ID); err != nil {
		t.Fatal(err)
	}
	release <- struct{}{}
	message := receiptAgentMessages(f.finished(t, 1))[0]
	awaitReceiptIdle(t, o, f.agents[0].ID)
	assertNoReceipt(t, message)
	agent, err := f.rooms.GetRoomAgent(context.Background(), f.agents[0].ID)
	if err != nil || agent.LastSyncedSeq != 0 || message.Status != "cancelled" {
		t.Fatalf("cancellation during final cleanup acknowledged consensus: %+v %+v %v", agent, message, err)
	}
}

func receiptOrchestrator(t *testing.T, f *fixture, driver *fakeDriver, configure func(*application.RoomServiceConfig), expectedFault string) *application.RoomService {
	t.Helper()
	config := application.RoomServiceConfig{Context: f.turnContext, Runs: f.runs, Files: sessionfiles.Store{}, Projects: f.projects, Rooms: f.rooms, Messages: f.messages, Gate: f.gate, Drivers: fakeRegistry{drivers: map[agentruntime.AgentType]application.StudioDriver{driver.kind: driver}}, Git: gitinspect.New(), Events: f.events, Observer: observer{}, Clock: clock{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	configure(&config)
	o, err := application.NewRoomService(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := o.Shutdown(ctx)
		if expectedFault == "" && err != nil {
			t.Error(err)
		} else if expectedFault != "" && (err == nil || !strings.Contains(err.Error(), expectedFault)) {
			t.Errorf("shutdown did not preserve persistence failure: %v", err)
		}
	})
	return o
}

func nextReceiptRequest(t *testing.T, requests <-chan agentruntime.TurnRequest) agentruntime.TurnRequest {
	t.Helper()
	select {
	case request := <-requests:
		return request
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not receive turn")
		return agentruntime.TurnRequest{}
	}
}

func awaitReceiptIdle(t *testing.T, o *application.RoomService, id string) {
	t.Helper()
	eventually(t, func() bool {
		return o.WithIdleAgents(context.Background(), []string{id}, func() error { return nil }) == nil
	})
}

func receiptAgentMessages(messages []chatroom.RoomMessage) []chatroom.RoomMessage {
	var result []chatroom.RoomMessage
	for _, message := range messages {
		if message.SenderKind == "agent" {
			result = append(result, message)
		}
	}
	return result
}

func assertNoReceipt(t *testing.T, message chatroom.RoomMessage) {
	t.Helper()
	for _, event := range message.TraceSteps {
		if event.Type == agentruntime.ContextSynced {
			t.Fatalf("ordinary turn recorded unsent context: %+v", message)
		}
	}
}

type receiptSummary struct{}

func (receiptSummary) GenerateSummary(context.Context, application.SummaryRequest) (string, error) {
	return "fixture handoff summary", nil
}

type failReceiptFinalGit struct {
	application.GitInspector
	calls atomic.Int32
}

func (g *failReceiptFinalGit) Snapshot(ctx context.Context, root string) (chatroom.GitSnapshot, error) {
	if g.calls.Add(1) > 1 {
		return chatroom.GitSnapshot{}, errors.New("fixture final git failed")
	}
	return g.GitInspector.Snapshot(ctx, root)
}

type gateReceiptFinalGit struct {
	application.GitInspector
	calls   atomic.Int32
	started chan struct{}
	release <-chan struct{}
}

func (g *gateReceiptFinalGit) Snapshot(ctx context.Context, root string) (chatroom.GitSnapshot, error) {
	if g.calls.Add(1) > 1 {
		close(g.started)
		select {
		case <-g.release:
		case <-ctx.Done():
			return chatroom.GitSnapshot{}, ctx.Err()
		}
	}
	return g.GitInspector.Snapshot(ctx, root)
}

// A new native session receives the file protocol before the exact user body.
func hasInitialPrompt(prompt, body string) bool {
	return strings.Contains(prompt, "本次会话你的交付目录是 ") && strings.HasSuffix(prompt, strings.TrimSpace(chatroom.StageDeliveryTemplate)+"\n\n"+body)
}
