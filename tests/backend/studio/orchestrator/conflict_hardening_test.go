package orchestrator_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
)

func TestConflictWriteUsesCurrentContextWhilePeerCancellationCleansUp(t *testing.T) {
	peerReady, peerCancelled, peerExit, currentTouch := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(peerExit) })
	a := &fakeDriver{kind: agentruntime.Codex, run: func(ctx context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "a"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "edit", TouchedFiles: []string{"README.md"}}); err != nil {
			return err
		}
		close(peerReady)
		<-ctx.Done()
		close(peerCancelled)
		<-peerExit
		return ctx.Err()
	}}
	b := &fakeDriver{kind: agentruntime.Antigravity, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		<-currentTouch
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "b"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "edit", TouchedFiles: []string{"README.md"}}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, a, b)
	if err := os.WriteFile(filepath.Join(f.root, "README.md"), []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "parallel", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	<-peerReady
	if err := f.o.CancelAgent(t.Context(), f.agents[0].ID); err != nil {
		t.Fatal(err)
	}
	<-peerCancelled
	close(currentTouch)
	f.finished(t, 1)
	release.Do(func() { close(peerExit) })
	rows := f.finished(t, 2)
	for _, row := range rows {
		if row.SenderAgentID == f.agents[1].ID && (row.Status != "completed" || row.ConflictAlert == nil) {
			t.Fatalf("peer cancelled context poisoned current turn: %+v", row)
		}
	}
}

type finalSnapshotBarrier struct {
	application.GitInspector
	calls   atomic.Int32
	entered chan struct{}
	release <-chan struct{}
}

func (g *finalSnapshotBarrier) Snapshot(ctx context.Context, root string) (chatroom.GitSnapshot, error) {
	if g.calls.Add(1) == 3 {
		close(g.entered)
		select {
		case <-g.release:
		case <-ctx.Done():
			return chatroom.GitSnapshot{}, ctx.Err()
		}
	}
	return g.GitInspector.Snapshot(ctx, root)
}
func TestFinishedDriverLeavesActiveSetBeforeSlowFinalSnapshot(t *testing.T) {
	ready, finishA, touchB := make(chan struct{}, 2), make(chan struct{}), make(chan struct{})
	releaseSnapshot := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(releaseSnapshot) })
	a := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "a"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "edit", TouchedFiles: []string{"README.md"}}); err != nil {
			return err
		}
		ready <- struct{}{}
		<-finishA
		return emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	b := &fakeDriver{kind: agentruntime.Antigravity, run: func(_ context.Context, _ agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := emit(agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "b"}); err != nil {
			return err
		}
		ready <- struct{}{}
		<-touchB
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, Name: "edit", TouchedFiles: []string{"README.md"}}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepare(t, a, b)
	if err := os.WriteFile(filepath.Join(f.root, "README.md"), []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	git := &finalSnapshotBarrier{GitInspector: gitinspect.New(), entered: make(chan struct{}), release: releaseSnapshot}
	o := orchestratorWithGit(t, f, f.messages, f.rooms, git, a, b)
	if _, err := o.PostMessage(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "parallel", MentionAll: true}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		<-ready
	}
	close(finishA)
	select {
	case <-git.entered:
	case <-time.After(time.Second):
		t.Fatal("final snapshot did not block")
	}
	close(touchB)
	f.finished(t, 1)
	release.Do(func() { close(releaseSnapshot) })
	for _, row := range f.finished(t, 2) {
		if row.ConflictAlert != nil {
			t.Fatalf("finished peer still participated in conflict: %+v", row)
		}
	}
}

type countingGit struct{ calls int }

func (g *countingGit) Snapshot(context.Context, string) (chatroom.GitSnapshot, error) {
	g.calls++
	return chatroom.GitSnapshot{}, nil
}
func (*countingGit) CanonicalPath(_ string, file string) (string, error) { return file, nil }
func TestWorkspaceValidatesAbsoluteProjectPathBeforeGit(t *testing.T) {
	f := prepare(t)
	sessions, err := application.NewSessionRolloverService(f.rollover, f.projects, f.consensus, receiptSummary{}, f.gate)
	if err != nil {
		t.Fatal(err)
	}
	git := &countingGit{}
	workspace, err := application.NewWorkspaceService(f.projects, f.rooms, f.messages, f.consensus, f.o, sessions, git, f.events)
	if err != nil {
		t.Fatal(err)
	}
	_, err = workspace.CreateProject(t.Context(), chatroom.Project{RootPath: "relative/project"})
	if !errors.Is(err, chatroom.ErrInvalidArgument) || git.calls != 0 {
		t.Fatalf("relative path reached Git: err=%v calls=%d", err, git.calls)
	}
}
