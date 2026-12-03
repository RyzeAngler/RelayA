package chatrepos_test

import (
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
)

func composerFor(t *testing.T, f *fixture) *application.ContextComposer {
	t.Helper()
	composer, err := application.NewContextComposer(f.projects, f.rooms, f.messages, f.consensus, f.rollovers)
	must(t, err)
	return composer
}

func contextAgent(t *testing.T, f *fixture) chatroom.RoomAgent {
	t.Helper()
	_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "OLD"})
	must(t, err)
	agent := f.agent
	agent.ProviderSessionID, agent.LastSyncedSeq = "native-fixed", 1
	must(t, f.rooms.UpdateRoomAgent(t.Context(), agent))
	return agent
}

func contextReceipt(t *testing.T, f *fixture, agent chatroom.RoomAgent, digest string) chatroom.RoomMessage {
	t.Helper()
	receipt, err := agentruntime.NewContextSynced(digest, agent.LastSyncedSeq, agent.ProviderSessionID)
	must(t, err)
	message, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{
		RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: agent.ID,
		Status: "completed", ContentMarkdown: "OWN_NATIVE_REPLY", TraceSteps: []agentruntime.NormalizedStreamEvent{receipt},
	})
	must(t, err)
	return message
}

func TestContextPromptExactThreeSectionFormat(t *testing.T) {
	f := newFixture(t)
	agent := contextAgent(t, f)
	_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: agent.ID, ContentMarkdown: "OWN"})
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "system", Status: "streaming", ContentMarkdown: "PARTIAL"})
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "xxx"})
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "FUTURE"})
	must(t, err)
	got, err := composerFor(t, f).ComposeThrough(t.Context(), agent.ID, 4)
	must(t, err)
	want := "项目共识：\n\n新增发言（1 < seq <= 4）\n\n本轮输入：\nxxx\n"
	if got.Prompt != want || !got.ConsensusIncluded || len(got.ConsensusDigest) != 64 {
		t.Fatalf("prompt = %q, want %q; context=%+v", got.Prompt, want, got)
	}
}

func TestConsensusReceiptPersistsBeyondQueuedCutoffAndComposerLifetime(t *testing.T) {
	f := newFixture(t)
	agent := contextAgent(t, f)
	_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "NEXT"})
	must(t, err)
	first, err := composerFor(t, f).ComposeThrough(t.Context(), agent.ID, 2)
	must(t, err)
	reply := contextReceipt(t, f, agent, first.ConsensusDigest)
	if reply.Seq <= 2 {
		t.Fatal("receipt must follow queued trigger")
	}
	// Fresh repository and composer instances recover the receipt from SQLite.
	rooms, err := sqlite.NewRoomsRepository(f.db)
	must(t, err)
	messages, err := sqlite.NewMessagesRepository(f.db)
	must(t, err)
	restarted, err := application.NewContextComposer(f.projects, rooms, messages, f.consensus, f.rollovers)
	must(t, err)
	next, err := restarted.ComposeThrough(t.Context(), agent.ID, 2)
	must(t, err)
	want := "新增发言（1 < seq <= 2）\n\n本轮输入：\nNEXT\n"
	if next.Prompt != want || next.ConsensusIncluded || next.ConsensusDigest != first.ConsensusDigest {
		t.Fatalf("persisted receipt above cutoff not recovered: %+v", next)
	}
}

func TestConsensusDigestTracksRenderedChangesWithoutMetadataChurn(t *testing.T) {
	for _, change := range []string{"metadata", "edit", "add", "delete", "clear"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t)
			agent := contextAgent(t, f)
			a, err := f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "decision", Title: "A", Content: "ALPHA"})
			must(t, err)
			b, err := f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "goal", Title: "B", Content: "BETA"})
			must(t, err)
			before, err := composerFor(t, f).Compose(t.Context(), agent.ID)
			must(t, err)
			contextReceipt(t, f, agent, before.ConsensusDigest)
			switch change {
			case "metadata":
				a.Pinned = true
				_, err = f.consensus.SaveConsensus(t.Context(), a)
			case "edit":
				a.Content = "CHANGED_DURING_TURN"
				_, err = f.consensus.SaveConsensus(t.Context(), a)
			case "add":
				_, err = f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "constraint", Title: "C", Content: "GAMMA"})
			case "delete", "clear":
				err = f.consensus.DeleteConsensus(t.Context(), a.ID)
				must(t, err)
				if change == "clear" {
					err = f.consensus.DeleteConsensus(t.Context(), b.ID)
				}
			}
			must(t, err)
			after, err := composerFor(t, f).Compose(t.Context(), agent.ID)
			must(t, err)
			changed := change != "metadata"
			if after.ConsensusIncluded != changed || (after.ConsensusDigest != before.ConsensusDigest) != changed {
				t.Fatalf("rendered content change=%s incorrectly handled: before=%+v after=%+v", change, before, after)
			}
			if changed != strings.HasPrefix(after.Prompt, "项目共识：\n") {
				t.Fatalf("consensus heading did not match inclusion: %q", after.Prompt)
			}
		})
	}
}

func TestConsensusConfirmationRequiresOwnCompletedCurrentNativeAndCursor(t *testing.T) {
	for _, mismatch := range []string{"failed", "cancelled", "streaming", "peer", "native", "cursor", "new-session"} {
		t.Run(mismatch, func(t *testing.T) {
			f := newFixture(t)
			agent := contextAgent(t, f)
			first, err := composerFor(t, f).Compose(t.Context(), agent.ID)
			must(t, err)
			receiptAgent := agent
			if mismatch == "native" {
				receiptAgent.ProviderSessionID = "other-native"
			}
			if mismatch == "cursor" {
				receiptAgent.LastSyncedSeq++
			}
			message := contextReceipt(t, f, receiptAgent, first.ConsensusDigest)
			switch mismatch {
			case "failed", "cancelled", "streaming":
				_, err = f.db.Exec(`UPDATE room_messages SET status=? WHERE id=?`, mismatch, message.ID)
			case "peer":
				peer, createErr := f.rooms.CreateRoomAgent(t.Context(), chatroom.RoomAgent{RoomID: f.room.ID, AgentType: agentruntime.Codex, DisplayName: "Peer"})
				must(t, createErr)
				_, err = f.db.Exec(`UPDATE room_messages SET sender_agent_id=? WHERE id=?`, peer.ID, message.ID)
			case "new-session":
				agent.ProviderSessionID = ""
				err = f.rooms.UpdateRoomAgent(t.Context(), agent)
			}
			must(t, err)
			next, err := composerFor(t, f).Compose(t.Context(), agent.ID)
			must(t, err)
			if !next.ConsensusIncluded || !strings.HasPrefix(next.Prompt, "项目共识：\n") {
				t.Fatalf("%s receipt incorrectly confirmed consensus: %+v", mismatch, next)
			}
		})
	}
}
