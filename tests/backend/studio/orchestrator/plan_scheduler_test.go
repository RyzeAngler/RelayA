package orchestrator_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/planfiles"
)

func planReply(emit func(agentruntime.NormalizedStreamEvent) error, nativeID, verdict string) error {
	return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: nativeID},
		agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: "---\nverdict: " + verdict + "\n---\n\nfixture findings"},
		agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
}

func newDraft(t *testing.T, f *fixture, nodes []chatroom.PlanNode) chatroom.ExecutionPlan {
	t.Helper()
	plan, err := f.plans.CreatePlan(t.Context(), chatroom.ExecutionPlan{RoomID: f.room.ID, SessionID: f.room.ActiveSessionID, Status: chatroom.PlanStatusDraft, ClientSubmissionID: nodes[0].ID, Nodes: nodes}, chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", Status: "completed", ContentMarkdown: "review the analysis"}, "")
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func nodeFor(f *fixture, id string, agentIndex int) chatroom.PlanNode {
	return chatroom.PlanNode{ID: id, Title: id, AgentID: f.agents[agentIndex].ID, Role: "analyst", Mode: chatroom.ModeReadOnly, Task: "Check " + id, Status: chatroom.NodeStatusPending, OutputFile: path.Join("docs", ".suxuan", f.room.ActiveSessionID, id+".md")}
}

func awaitPlan(t *testing.T, f *fixture, id string, status chatroom.PlanStatus) chatroom.ExecutionPlan {
	t.Helper()
	var plan chatroom.ExecutionPlan
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		plan, err = f.plans.GetPlan(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Status == status {
			return plan
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("waiting for %s: %+v", status, plan)
	return plan
}

func TestPlanReworkReusesNativeSessionsAndRewiresDownstream(t *testing.T) {
	requests := make(chan agentruntime.TurnRequest, 5)
	driver := func(kind agentruntime.AgentType, verdicts ...string) *fakeDriver {
		turn := 0
		return &fakeDriver{kind: kind, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
			if turn >= len(verdicts) {
				return fmt.Errorf("unexpected extra turn")
			}
			requests <- r
			verdict := verdicts[turn]
			turn++
			return planReply(emit, "native-"+string(kind), verdict)
		}}
	}
	f := prepare(t, driver(agentruntime.Codex, "done", "done", "done"), driver(agentruntime.Antigravity, "needs_fix", "pass"))
	// The existing Antigravity member has already run a chat turn before Studio learned the protocol.
	existing := f.agents[1]
	existing.ProviderSessionID = "native-antigravity"
	if err := f.rooms.UpdateRoomAgent(t.Context(), existing); err != nil {
		t.Fatal(err)
	}
	if _, err := f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "constraint", Title: "Stable API", Content: "keep native binding", Pinned: true}); err != nil {
		t.Fatal(err)
	}
	scheduler := application.NewPlanScheduler(f.plans, f.o, planfiles.Store{})
	analysis, review, summary := nodeFor(f, "analyze", 0), nodeFor(f, "review", 1), nodeFor(f, "summary", 0)
	review.Role = "verifier"
	review.DependsOn = []string{analysis.ID}
	review.InputFiles = []string{analysis.OutputFile}
	review.OnNeedsFix = &chatroom.LoopPolicy{ReturnToNodeID: analysis.ID, MaxRounds: 1}
	summary.DependsOn = []string{review.ID}
	summary.InputFiles = []string{review.OutputFile}
	plan := newDraft(t, f, []chatroom.PlanNode{analysis, review, summary})
	if _, err := scheduler.Confirm(t.Context(), f.room.ID, plan.ID); err != nil {
		t.Fatal(err)
	}
	plan = awaitPlan(t, f, plan.ID, chatroom.PlanStatusCompleted)
	if len(plan.Nodes) != 5 {
		t.Fatalf("rework pair absent: %+v", plan.Nodes)
	}
	fix, verify := plan.Nodes[3], plan.Nodes[4]
	if summary := plan.Nodes[2]; summary.DependsOn[0] != verify.ID || summary.InputFiles[0] != verify.OutputFile || verify.DependsOn[0] != fix.ID {
		t.Fatalf("incorrect rework topology: %+v", plan.Nodes)
	}
	for index := range 5 {
		r := <-requests
		if !r.NoFileEditHint || strings.Contains(r.Prompt, "[Suxuan Studio Protocol") != (index < 2) || (r.ProviderSessionID == "") != (index == 0) || strings.Contains(r.Prompt, "keep native binding") != (index < 2) {
			t.Fatalf("wrong native session or task card on turn %d: %+v", index, r)
		}
	}
	for _, node := range plan.Nodes {
		artifact, err := (planfiles.Store{}).ReadPlanArtifact(f.root, plan, node.ID)
		if err != nil || !strings.Contains(artifact, "session_id: "+plan.SessionID) || !strings.Contains(artifact, "node_id: "+node.ID) || !strings.Contains(artifact, "fixture findings") || node.MessageID == "" {
			t.Fatalf("artifact %s = %s, %v", node.ID, artifact, err)
		}
	}
	file := path.Join("docs", ".suxuan", plan.SessionID, "plan-01.json")
	if _, err := os.Stat(filepath.Join(f.root, file)); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("git", "-C", f.root, "check-ignore", file).Run(); err != nil {
		t.Fatalf("snapshot not excluded: %v", err)
	}
}

func TestBlockedNodeCanRetryWithInstructionsAndFreshArtifact(t *testing.T) {
	calls := 0
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		calls++
		if calls == 1 {
			return planReply(emit, "native", "blocked")
		}
		if !strings.Contains(r.Prompt, "limit to README") {
			return errors.New("missing human instruction")
		}
		return planReply(emit, "native", "done")
	}}
	f := prepareDirectory(t, observer{}, false, driver)
	scheduler := application.NewPlanScheduler(f.plans, f.o, planfiles.Store{})
	node := nodeFor(f, "inspect", 0)
	plan := newDraft(t, f, []chatroom.PlanNode{node})
	if _, err := scheduler.Confirm(t.Context(), f.room.ID, plan.ID); err != nil {
		t.Fatal(err)
	}
	plan = awaitPlan(t, f, plan.ID, chatroom.PlanStatusPaused)
	if plan.Nodes[0].Verdict != chatroom.VerdictBlocked {
		t.Fatalf("unexpected pause: %+v", plan)
	}
	if _, err := scheduler.Resume(t.Context(), f.room.ID, plan.ID, node.ID, "retry", "limit to README"); err != nil {
		t.Fatal(err)
	}
	plan = awaitPlan(t, f, plan.ID, chatroom.PlanStatusCompleted)
	if plan.Nodes[0].OutputFile == node.OutputFile {
		t.Fatal("retry overwrote blocked evidence")
	}
	old, err := os.ReadFile(filepath.Join(f.root, node.OutputFile))
	if err != nil || !strings.Contains(string(old), "verdict: blocked") {
		t.Fatalf("original evidence %s, err=%v", old, err)
	}
}

func TestWorkspaceLockReadersAndCanceledWriter(t *testing.T) {
	lock := application.NewWorkspaceLock()
	root := t.TempDir()
	read := func() func() {
		release, err := lock.Acquire(t.Context(), root, false)
		if err != nil {
			t.Fatal(err)
		}
		return release
	}
	first, second := read(), read()
	first()
	first()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	if _, err := lock.Acquire(ctx, root, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("writer entered active read: %v", err)
	}
	second()
	release, err := lock.Acquire(t.Context(), root, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx2, cancel2 := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel2()
	if _, err := lock.Acquire(ctx2, root, false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("reader entered active write: %v", err)
	}
}

func TestPlanArtifactRejectsSymlinkAndTraversal(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("unrelated"), 0644); err != nil {
		t.Fatal(err)
	}
	plan := chatroom.ExecutionPlan{SessionID: "session", Nodes: []chatroom.PlanNode{{ID: "a", OutputFile: "../outside.md"}}}
	if _, err := (planfiles.Store{}).ReadPlanArtifact(root, plan, "a"); !errors.Is(err, chatroom.ErrInvalidArgument) {
		t.Fatal(err)
	}
	plan.Nodes[0].OutputFile = "docs/.suxuan/session/output.md"
	filename := filepath.Join(root, plan.Nodes[0].OutputFile)
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filename); err != nil {
		t.Fatal(err)
	}
	if data, err := (planfiles.Store{}).ReadPlanArtifact(root, plan, "a"); err == nil || data != "" {
		t.Fatalf("escaped session: %q %v", data, err)
	}
}

func TestCancelPlanOnlyStopsItsOwnJobs(t *testing.T) {
	started := make(chan struct{})
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if strings.Contains(r.Prompt, "Check slow") {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		}
		return planReply(emit, "native", "done")
	}}
	f := prepare(t, driver)
	scheduler := application.NewPlanScheduler(f.plans, f.o, planfiles.Store{})
	first := newDraft(t, f, []chatroom.PlanNode{nodeFor(f, "slow", 0)})
	second := newDraft(t, f, []chatroom.PlanNode{nodeFor(f, "queued", 0)})
	if _, err := scheduler.Confirm(t.Context(), f.room.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("worker not started")
	}
	if _, err := scheduler.Confirm(t.Context(), f.room.ID, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Cancel(t.Context(), f.room.ID, first.ID); err != nil {
		t.Fatal(err)
	}
	plan := awaitPlan(t, f, second.ID, chatroom.PlanStatusCompleted)
	cancelled := awaitPlan(t, f, first.ID, chatroom.PlanStatusCanceled)
	if cancelled.Nodes[0].Status != chatroom.NodeStatusSkipped || plan.Nodes[0].Status != chatroom.NodeStatusCompleted {
		t.Fatalf("cancel leaked across plans: %+v %+v", cancelled, plan)
	}
}
