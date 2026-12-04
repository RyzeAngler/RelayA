package chatrepos_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
)

func TestSharedMemoryAppendsOnceAndRecoversOnlyMatchingTail(t *testing.T) {
	f := newFixture(t)
	s := application.NewSessionMemoryService(f.rooms, f.projects, f.messages, sqlite.NewMemoryRepository(f.db))
	ctx := t.Context()
	req := application.MemoryRequest{RequestID: uuid.NewString(), Content: "统一保留客户编号\n与原始时间戳"}
	session := f.room.ActiveSessionID
	record, err := s.Append(ctx, f.room.ID, session, req)
	must(t, err)
	if record.Agent != "user" || record.Timestamp == "" {
		t.Fatal(record)
	}
	replay, err := s.Append(ctx, f.room.ID, session, req)
	must(t, err)
	if replay != record {
		t.Fatal("repeated request changed the record")
	}
	filename := filepath.Join(f.project.RootPath, "docs", ".suxuan", session, "memory.jsonl")
	full, err := os.ReadFile(filename)
	must(t, err)
	var fields map[string]any
	must(t, json.Unmarshal(full, &fields))
	if len(fields) != 3 || bytes.Count(full, []byte("\n")) != 1 {
		t.Fatal("unexpected public JSONL format")
	}
	// Crash after fsync and before the database confirmation.
	_, err = f.db.Exec("UPDATE studio_memory_appends SET committed=0")
	must(t, err)
	entries, err := s.List(ctx, f.room.ID, session)
	must(t, err)
	if len(entries) != 1 || entries[0] != record {
		t.Fatal("durable record was not recovered")
	}
	// Crash during the file write. Only a proven prefix of the exact request
	// can be completed, including an explicit re-submission after UI restart.
	_, err = f.db.Exec("UPDATE studio_memory_appends SET committed=0")
	must(t, err)
	must(t, os.Truncate(filename, 15))
	_, err = s.Append(ctx, f.room.ID, session, application.MemoryRequest{RequestID: uuid.NewString(), Content: "different"})
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("mismatched recovery: %v", err)
	}
	short, err := os.ReadFile(filename)
	must(t, err)
	if !bytes.Equal(short, full[:15]) {
		t.Fatal("unmatched input modified original")
	}
	req.RequestID = uuid.NewString()
	_, err = s.Append(ctx, f.room.ID, session, req)
	must(t, err)
	_, err = s.Append(ctx, f.room.ID, session, req)
	must(t, err)
	restored, err := os.ReadFile(filename)
	must(t, err)
	if !bytes.Equal(restored, full) {
		t.Fatal("recovery changed the record")
	}
}
func TestFileSessionBodyOnlyAppearsInLiveReadback(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	const secret = "ONLY-IN-LIVE-OUTPUT-1ca34"
	m, err := f.messages.AppendMessage(ctx, chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "agent", SenderAgentID: f.agent.ID, Status: "queued"})
	must(t, err)
	m.Status, m.ContentMarkdown, m.GitDiffStat = "completed", secret, secret
	m.TraceSteps = []agentruntime.NormalizedStreamEvent{{Type: agentruntime.TextDelta, Text: secret}, {Type: agentruntime.Completed, FinalText: secret, RawJSON: json.RawMessage(`{"nested":"` + secret + `"}`)}}
	m, err = f.messages.UpdateMessage(ctx, m)
	must(t, err)
	live, err := f.messages.MessageByID(ctx, m.RoomID, m.ID)
	must(t, err)
	if live.ContentMarkdown != secret {
		t.Fatal("lost live reply")
	}
	s := application.NewSessionMemoryService(f.rooms, f.projects, f.messages, sqlite.NewMemoryRepository(f.db))
	req := application.MemoryRequest{RequestID: uuid.NewString(), SourceMessageID: m.ID, Content: secret}
	e, err := s.Append(ctx, m.RoomID, f.room.ActiveSessionID, req)
	must(t, err)
	if e.Agent != f.agent.ArtifactDir {
		t.Fatal("wrong shared memory attribution")
	}
	req.Content = "wrong source"
	if _, err = s.Append(ctx, m.RoomID, f.room.ActiveSessionID, req); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatal("accepted spoofed source")
	}
	var order int
	var name, dbPath string
	must(t, f.db.QueryRow("PRAGMA database_list").Scan(&order, &name, &dbPath))
	for _, path := range []string{dbPath, dbPath + "-wal"} {
		data, err := os.ReadFile(path)
		must(t, err)
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("agent output reached %s", filepath.Base(path))
		}
	}
	fresh, err := sqlite.NewMessagesRepository(f.db)
	must(t, err)
	msgs, err := fresh.MessagesAfter(ctx, m.RoomID, 0)
	must(t, err)
	if len(msgs) != 1 || !msgs[0].BodyUnavailable || msgs[0].ContentMarkdown != "" || msgs[0].ID != m.ID {
		t.Fatal("restart lost availability state")
	}
}
