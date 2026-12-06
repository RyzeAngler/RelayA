package orchestrator_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestDifferentAgentsRunConcurrentlyAndPersistPreciseFileConflicts(t *testing.T) {
	for _, overlap := range []bool{false, true} {
		for _, withGit := range []bool{true, false} {
			name := map[bool]string{false: "different_files", true: "same_file"}[overlap] + map[bool]string{false: "_ordinary_directory", true: "_git_repository"}[withGit]
			t.Run(name, func(t *testing.T) { verifyParallelFileChanges(t, overlap, withGit) })
		}
	}
}

func verifyParallelFileChanges(t *testing.T, overlap, withGit bool) {
	t.Helper()
	driver, entered, proceed, tools, finish := parallelFileDrivers()
	second := "other.txt"
	if overlap {
		second = "README.md"
	}
	f := prepareDirectory(t, observer{}, withGit, driver(agentruntime.Codex, "./README.md"), driver(agentruntime.Antigravity, second))
	user, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "parallel", MentionAll: true})
	if err != nil || user.SenderKind != "user" || user.Status != "completed" {
		t.Fatalf("user message not committed first: %+v, %v", user, err)
	}
	for range 2 {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("agents did not run concurrently")
		}
	}
	close(proceed)
	for range 2 {
		select {
		case <-tools:
		case <-time.After(2 * time.Second):
			t.Fatal("tool event did not finish")
		}
	}
	if overlap {
		eventually(t, func() bool {
			for _, event := range f.events.events() {
				if event.Type == "conflict.detected" && len(event.Conflict.Files) == 1 && event.Conflict.Files[0] == "README.md" && len(event.Conflict.RoomAgentIDs) == 2 {
					return true
				}
			}
			return false
		})
	}
	close(finish)
	for _, message := range f.finished(t, 2) {
		if message.SenderKind != "agent" {
			continue
		}
		if message.Status != "completed" || (message.ConflictAlert != nil) != overlap {
			t.Fatalf("unexpected turn result: %+v", message)
		}
		if overlap && len(message.ConflictAlert.RoomAgentIDs) != 2 {
			t.Fatalf("conflict not persisted on both messages: %+v", message)
		}
	}
}

func parallelFileDrivers() (func(agentruntime.AgentType, string) *fakeDriver, chan string, chan struct{}, chan struct{}, chan struct{}) {
	entered := make(chan string, 2)
	proceed := make(chan struct{})
	tools := make(chan struct{}, 2)
	finish := make(chan struct{})
	driver := func(kind agentruntime.AgentType, file string) *fakeDriver {
		return &fakeDriver{kind: kind, run: func(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
			entered <- request.RoomAgentID
			select {
			case <-proceed:
			case <-ctx.Done():
				return ctx.Err()
			}
			if err := os.WriteFile(filepath.Join(request.WorkingDir, file), []byte("fixture change"), 0600); err != nil {
				return err
			}
			if err := emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "session-" + request.RoomAgentID}, agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "apply_patch", CapabilityKind: "tool", TouchedFiles: []string{file}}); err != nil {
				return err
			}
			tools <- struct{}{}
			select {
			case <-finish:
			case <-ctx.Done():
				return ctx.Err()
			}
			return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "done"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
		}}
	}
	return driver, entered, proceed, tools, finish
}

func TestSameAgentQueuesThreeTurnsWithFixedSessionAndVerbatimInputs(t *testing.T) {
	var requestsMu sync.Mutex
	requests := []agentruntime.TurnRequest{}
	var active, peak atomic.Int32
	firstStarted := make(chan struct{})
	release := make(chan struct{})
	var first atomic.Bool
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		count := active.Add(1)
		defer active.Add(-1)
		if count > peak.Load() {
			peak.Store(count)
		}
		requestsMu.Lock()
		requests = append(requests, request)
		requestsMu.Unlock()
		if !first.Swap(true) {
			close(firstStarted)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		id := request.ProviderSessionID
		if id == "" {
			id = "fixed-session"
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: id}, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "answer"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	inputs := []string{"request-one", "request-two", "request-three"}
	for i, text := range inputs {
		_, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: text, AgentIDs: []string{f.agents[0].ID}})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			<-firstStarted
		}
	}
	close(release)
	f.finished(t, 3)
	awaitReceiptIdle(t, f.o, f.agents[0].ID)
	requestsMu.Lock()
	defer requestsMu.Unlock()
	if len(requests) != 3 || peak.Load() != 1 {
		t.Fatalf("requests lost or overlapped: %d peak %d", len(requests), peak.Load())
	}
	if requests[0].ProviderSessionID != "" || requests[1].ProviderSessionID != "fixed-session" || requests[2].ProviderSessionID != "fixed-session" {
		t.Fatalf("session fragmented: %+v", requests)
	}
	for index, request := range requests {
		if request.NoFileEditHint {
			t.Fatal("worker turn unexpectedly restricted")
		}
		if index == 0 && !hasInitialPrompt(request.Prompt, inputs[index]) || index != 0 && request.Prompt != inputs[index] {
			t.Fatalf("queued turn %d: got %q, want %q", index, request.Prompt, inputs[index])
		}
	}
}

func TestCancelRetainsCapturedSessionWithoutAdvancingCursorAndWaitsDriverCleanup(t *testing.T) {
	started := make(chan struct{})
	cleaned := make(chan struct{})
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "retained-session"}); err != nil {
			return err
		}
		close(started)
		<-ctx.Done()
		close(cleaned)
		return ctx.Err()
	}}
	f := prepare(t, driver)
	_, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "cancel", MentionAll: true})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	current, err := f.rooms.GetRoomAgent(context.Background(), f.agents[0].ID)
	if err != nil || current.ProviderSessionID != "retained-session" {
		t.Fatalf("session was not immediately persisted: %+v %v", current, err)
	}
	if err := f.o.CancelRoom(context.Background(), f.room.ID); err != nil {
		t.Fatal(err)
	}
	messages := f.finished(t, 1)
	for _, message := range messages {
		if message.SenderKind == "agent" && message.Status != "cancelled" {
			t.Fatalf("cancel reported completion: %+v", message)
		}
	}
	if err := f.o.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cleaned:
	default:
		t.Fatal("shutdown returned before driver cleanup")
	}
	agent, err := f.rooms.GetRoomAgent(context.Background(), f.agents[0].ID)
	if err != nil || agent.ProviderSessionID != "retained-session" || agent.LastSyncedSeq != 0 || agent.TurnStatus != "idle" || agent.LastError != "" {
		t.Fatalf("cancel mutated session/cursor: %+v %v", agent, err)
	}
}

func TestGitGlobalChangesAreNeverAttributedAsAgentTouchedFiles(t *testing.T) {
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := os.WriteFile(filepath.Join(request.WorkingDir, "unattributed.txt"), []byte("other actor"), 0600); err != nil {
			return err
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "session"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, driver)
	if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "inspect", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	for _, message := range f.finished(t, 1) {
		if message.SenderKind == "agent" {
			if len(message.TouchedFiles) != 0 || !strings.Contains(message.GitDiffStat, "归属未确认") {
				t.Fatalf("Git changes misattributed: %+v", message)
			}
		}
	}
}

func TestMissingCompletionAndSessionReplacementAreFailures(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing_completion", true: "changed_session"}[replace], func(t *testing.T) {
			driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
				if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "first"}); err != nil {
					return err
				}
				if replace {
					return emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "replacement"})
				}
				return nil
			}}
			f := prepare(t, driver)
			if _, err := f.o.PostMessage(context.Background(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "failure", MentionAll: true}); err != nil {
				t.Fatal(err)
			}
			for _, message := range f.finished(t, 1) {
				if message.SenderKind == "agent" && message.Status != "failed" {
					t.Fatalf("false completion: %+v", message)
				}
			}
			eventually(t, func() bool {
				agent, err := f.rooms.GetRoomAgent(context.Background(), f.agents[0].ID)
				return err == nil && agent.TurnStatus == "error" && agent.ProviderSessionID == "first" && agent.LastSyncedSeq == 0
			})
		})
	}
	if err := (chatroom.HandoffPolicy{MaxHops: 2}).Validate(3, true); err == nil {
		t.Fatal("unbounded handoff accepted")
	}
	if err := (chatroom.HandoffPolicy{MaxHops: 2}).Validate(1, false); err == nil {
		t.Fatal("assistant text could schedule handoff")
	}
}
