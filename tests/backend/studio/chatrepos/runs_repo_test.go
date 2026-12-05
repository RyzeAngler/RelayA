package chatrepos_test

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	studiodb "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

func TestHostSessionIsDistinctAndClearedAfterRemoval(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	f.agent.ProviderSessionID = "worker-native"
	must(t, f.rooms.UpdateRoomAgent(ctx, f.agent))
	room, err := f.rooms.UpdateOrchestration(ctx, f.room.ID, f.agent.ID, true)
	must(t, err)
	err = f.rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, room.HostAgentID, "worker-native")
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("host reused worker native session: %v", err)
	}
	must(t, f.rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, room.HostAgentID, "host-native"))
	if err := f.rooms.BindHostSession(ctx, room.ID, room.ActiveSessionID, room.HostAgentID, "second-host"); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("host binding replaced without session reset: %v", err)
	}
	f.agent.ProviderSessionID = "host-native"
	if err := f.rooms.UpdateRoomAgent(ctx, f.agent); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("worker reused host binding: %v", err)
	}
	worker, err := f.rooms.GetRoomAgent(ctx, f.agent.ID)
	must(t, err)
	if worker.ProviderSessionID != "worker-native" {
		t.Fatal("host changed worker session")
	}
	must(t, f.rooms.DeleteRoomAgent(ctx, worker.ID))
	room, err = f.rooms.GetRoom(ctx, room.ID)
	must(t, err)
	if room.HostAgentID != "" || room.HostProviderSessionID != "" || room.AlwaysUseHost {
		t.Fatalf("dangling host after member removal: %+v", room)
	}
}

func runFixture(t *testing.T, f *fixture, prefix string, agentIDs ...string) (*sqlite.RunsRepository, chatroom.RoomMessage, chatroom.Run) {
	t.Helper()
	store, err := sqlite.NewRunsRepository(f.db, f.db, f.messages)
	must(t, err)
	m := chatroom.RoomMessage{ID: prefix + "-source", RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "Inspect source", RequestDigest: "request-digest"}
	run := chatroom.Run{ID: prefix, SessionID: f.room.ActiveSessionID, RoomID: f.room.ID, TriggerMsgID: m.ID}
	for _, id := range agentIDs {
		run.Turns = append(run.Turns, chatroom.Turn{ID: id, AgentID: f.agent.ID, MessageID: "reply-" + id, Task: "task " + id})
	}
	return store, m, run
}

func TestAtomicRunCreationAndIdempotentReplay(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	s, m, r := runFixture(t, f, "run", "a", "b")
	r.Edges = []chatroom.TurnEdge{{FromTurnID: "a", ToTurnID: "b"}}
	r.Turns[1].AgentID = "removed"
	if _, _, err := s.CreateRunAtomic(ctx, m, r); err == nil {
		t.Fatal("accepted missing room member")
	}
	history, err := f.messages.MessagesAfter(ctx, f.room.ID, 0)
	must(t, err)
	if len(history) != 0 {
		t.Fatalf("partial graph committed messages: %v", history)
	}
	r.Turns[1].AgentID = f.agent.ID
	first, created, err := s.CreateRunAtomic(ctx, m, r)
	must(t, err)
	if !created || first.DerivedStatus() != "running" || first.Turns[1].Status != chatroom.TurnPending {
		t.Fatalf("created=%v first=%+v", created, first)
	}
	r.ID = "retry-run-id"
	replay, created, err := s.CreateRunAtomic(ctx, m, r)
	must(t, err)
	if created || replay.ID != first.ID || len(replay.Turns) != 2 || !slices.Equal(replay.Edges, first.Edges) {
		t.Fatalf("replay=%+v", replay)
	}
	m.RequestDigest = "different"
	if _, _, err = s.CreateRunAtomic(ctx, m, r); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("conflicting replay = %v", err)
	}
	history, err = f.messages.MessagesAfter(ctx, f.room.ID, 0)
	must(t, err)
	if len(history) != 3 || history[1].ID != "reply-a" || history[2].ReplyToMessageID != m.ID {
		t.Fatalf("invalid persisted transcript: %+v", history)
	}
	if err = f.rooms.DeleteRoomAgent(ctx, f.agent.ID); !errors.Is(err, chatroom.ErrAgentBusy) {
		t.Fatalf("removed pending member: %v", err)
	}
	if err = f.rooms.DeleteRoom(ctx, f.room.ID); !errors.Is(err, chatroom.ErrAgentBusy) {
		t.Fatalf("removed pending room: %v", err)
	}
	if _, err = f.rooms.ResetRoomSession(ctx, f.room.ID, f.room.ActiveSessionID); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("reset pending session: %v", err)
	}
}

func TestConcurrentClaimsAndTransitiveFailure(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	s, m, r := runFixture(t, f, "run", "upstream", "child", "grandchild", "independent")
	r.Edges = []chatroom.TurnEdge{{FromTurnID: "upstream", ToTurnID: "child"}, {FromTurnID: "child", ToTurnID: "grandchild"}}
	_, _, err := s.CreateRunAtomic(ctx, m, r)
	must(t, err)
	var n int
	var schema, path string
	must(t, f.db.QueryRow("PRAGMA database_list").Scan(&n, &schema, &path))
	pools, err := studiodb.OpenPools(ctx, path)
	must(t, err)
	defer pools.Close()
	otherMessages, err := sqlite.NewMessagesRepository(pools.WriterDB)
	must(t, err)
	other, err := sqlite.NewRunsRepository(pools.WriterDB, pools.ReaderDB, otherMessages)
	must(t, err)
	start := make(chan struct{})
	results := make(chan []chatroom.Turn, 2)
	var wg sync.WaitGroup
	for _, store := range []*sqlite.RunsRepository{s, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			turns, err := store.ClaimReadyTurns(ctx, r.ID)
			if err != nil {
				t.Error(err)
			}
			results <- turns
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var claimed []chatroom.Turn
	for batch := range results {
		claimed = append(claimed, batch...)
	}
	if len(claimed) != 2 || claimed[0].ID != "upstream" || claimed[1].ID != "independent" {
		t.Fatalf("double claim, ordered roots=%v", claimed)
	}
	_, err = s.StartTurn(ctx, "upstream")
	must(t, err)
	if _, err = s.CancelUnstartedTurn(ctx, "upstream"); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("unstarted cancellation stole running turn: %v", err)
	}
	changed, err := s.FinishTurn(ctx, "upstream", chatroom.TurnFailed, "broken", nil, nil)
	must(t, err)
	if len(changed) != 3 {
		t.Fatalf("failed branch=%v", changed)
	}
	run, err := other.GetRun(ctx, r.ID)
	must(t, err)
	for _, i := range []int{1, 2} {
		turn := run.Turns[i]
		if turn.Status != chatroom.TurnSkipped || turn.BlockedBy != "upstream" {
			t.Fatalf("downstream: %+v", turn)
		}
		msg, err := f.messages.MessageByID(ctx, f.room.ID, turn.MessageID)
		must(t, err)
		if msg.Status != "skipped" {
			t.Fatalf("dangling skipped reply=%+v", msg)
		}
	}
	if run.DerivedStatus() != "running" || run.Turns[3].Status != chatroom.TurnQueued {
		t.Fatalf("independent branch: %+v", run)
	}
	_, err = s.StartTurn(ctx, "independent")
	must(t, err)
	reply, err := f.messages.MessageByID(ctx, f.room.ID, run.Turns[3].MessageID)
	must(t, err)
	reply.ContentMarkdown = "live response"
	seq := reply.Seq
	_, err = s.FinishTurn(ctx, "independent", chatroom.TurnCompleted, "", nil, &reply)
	must(t, err)
	actual, err := f.messages.MessageByID(ctx, f.room.ID, reply.ID)
	must(t, err)
	if actual.Seq <= seq || actual.ContentMarkdown != reply.ContentMarkdown || actual.Status != "completed" {
		t.Fatalf("final reply=%+v", actual)
	}
	run, err = other.GetRun(ctx, r.ID)
	must(t, err)
	if run.DerivedStatus() != "failed" {
		t.Fatalf("terminal run=%+v", run)
	}
	if _, err = s.FinishTurn(ctx, "upstream", chatroom.TurnCompleted, "", nil, nil); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("late result accepted: %v", err)
	}
}

func TestReconcileFailsOrphansAndResumesUnclaimedRuns(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	s, m, r := runFixture(t, f, "interrupted", "a", "b", "c")
	r.Edges = []chatroom.TurnEdge{{FromTurnID: "b", ToTurnID: "c"}}
	_, _, err := s.CreateRunAtomic(ctx, m, r)
	must(t, err)
	_, err = s.ClaimReadyTurns(ctx, r.ID)
	must(t, err)
	_, err = s.StartTurn(ctx, "a")
	must(t, err)
	_, m, r = runFixture(t, f, "unclaimed", "d")
	_, _, err = s.CreateRunAtomic(ctx, m, r)
	must(t, err)
	pending, err := s.ReconcileInterruptedTurns(ctx)
	must(t, err)
	if !slices.Equal(pending, []string{"unclaimed"}) {
		t.Fatalf("pending=%v", pending)
	}
	run, err := s.GetRun(ctx, "interrupted")
	must(t, err)
	for _, turn := range run.Turns[:2] {
		if turn.Status != chatroom.TurnFailed || turn.ErrorText != "studio process restarted" || turn.FinishedAt == nil {
			t.Fatalf("orphan=%+v", turn)
		}
	}
	if run.Turns[2].Status != chatroom.TurnSkipped || run.Turns[2].BlockedBy != "b" {
		t.Fatalf("interrupted dependency=%+v", run)
	}
	changed, err := s.CancelUnstartedTurn(ctx, "d")
	must(t, err)
	if len(changed) != 1 || changed[0].Status != chatroom.TurnCancelled {
		t.Fatalf("cancelled=%v", changed)
	}
	pending, err = s.ReconcileInterruptedTurns(ctx)
	must(t, err)
	if len(pending) != 0 {
		t.Fatalf("dangling runs: %v", pending)
	}
	reset, err := f.rooms.ResetRoomSession(ctx, f.room.ID, f.room.ActiveSessionID)
	must(t, err)
	history, err := s.ListRuns(ctx, f.room.ID, f.room.ActiveSessionID)
	must(t, err)
	if reset.ActiveSessionID == f.room.ActiveSessionID || len(history) != 2 {
		t.Fatalf("session history lost: %+v", history)
	}
}

func TestRunReservesEveryNamedOutputBeforeDispatch(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	s, user, run := runFixture(t, f, "first", "a")
	run.Turns[0].Outputs = []chatroom.DeliverySpec{{Path: "codex/first.md"}, {Path: "codex/review.md"}}
	_, _, err := s.CreateRunAtomic(ctx, user, run)
	must(t, err)
	_, user, run = runFixture(t, f, "second", "b")
	run.Turns[0].Outputs = []chatroom.DeliverySpec{{Path: "codex/REVIEW.md"}}
	_, _, err = s.CreateRunAtomic(ctx, user, run)
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("second writer accepted reserved path: %v", err)
	}
	if _, err = f.messages.MessageByID(ctx, f.room.ID, user.ID); !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("conflicting submission wrote a message: %v", err)
	}
}

func TestTerminalReplyFailureRollsBackTurnAndCascade(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	s, m, run := runFixture(t, f, "run", "a", "b")
	run.Edges = []chatroom.TurnEdge{{FromTurnID: "a", ToTurnID: "b"}}
	_, _, err := s.CreateRunAtomic(ctx, m, run)
	must(t, err)
	_, err = s.ClaimReadyTurns(ctx, run.ID)
	must(t, err)
	_, err = s.StartTurn(ctx, "a")
	must(t, err)
	reply, err := f.messages.MessageByID(ctx, f.room.ID, "reply-a")
	must(t, err)
	reply.Seq++
	_, err = s.FinishTurn(ctx, "a", chatroom.TurnFailed, "failure", nil, &reply)
	if err == nil {
		t.Fatal("accepted stale reply")
	}
	run, err = s.GetRun(ctx, run.ID)
	must(t, err)
	if run.Turns[0].Status != chatroom.TurnRunning || run.Turns[1].Status != chatroom.TurnPending {
		t.Fatalf("terminal commit was only partly rolled back: %+v", run)
	}
}
