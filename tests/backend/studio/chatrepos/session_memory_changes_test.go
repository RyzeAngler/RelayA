package chatrepos_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
)

func TestSharedMemoryChangesKeepOrderAndOriginalReceipts(t *testing.T) {
	f := newFixture(t)
	repo := sqlite.NewMemoryRepository(f.db)
	ctx := t.Context()
	room, session, root := f.room.ID, f.room.ActiveSessionID, f.project.RootPath
	s := application.NewSessionMemoryService(f.rooms, f.projects, f.messages, repo)
	path := filepath.Join(root, "docs", ".suxuan", session, "memory.jsonl")
	// The middle entry is a user-saved excerpt from an authenticated member reply.
	msg, err := f.messages.AppendMessage(ctx, chatroom.RoomMessage{RoomID: room, SenderKind: "agent", SenderAgentID: f.agent.ID, Status: "queued"})
	must(t, err)
	msg.Status, msg.ContentMarkdown = "completed", "only-in-member-source"
	msg, err = f.messages.UpdateMessage(ctx, msg)
	must(t, err)
	entries := []application.MemoryEntry{}
	requests := []application.MemoryRequest{{Content: "before"}, {Content: msg.ContentMarkdown, SourceMessageID: msg.ID}, {Content: "after"}}
	for i := range requests {
		requests[i].RequestID = uuid.NewString()
		e, err := s.Append(ctx, room, session, requests[i])
		must(t, err)
		if e.ID != requests[i].RequestID || e.Version != 1 {
			t.Fatalf("append identity: %+v", e)
		}
		entries = append(entries, e)
	}
	initial, err := os.ReadFile(path)
	must(t, err)
	original := entries[1]
	edit := application.MemoryChangeRequest{RequestID: uuid.NewString(), ExpectedVersion: 1, Content: "edited-by-user, with a longer line\nsecond line"}
	receipt, err := s.Change(ctx, room, session, original.ID, "edit", edit)
	must(t, err)
	if receipt.Status != "edited" || receipt.Version != 2 || len(receipt.Digest) != 64 || receipt.ID != original.ID {
		t.Fatal(receipt)
	}
	entries[1] = application.MemoryEntry{ID: original.ID, Version: 2, Timestamp: original.Timestamp, Agent: "user", Content: edit.Content}
	got, err := s.List(ctx, room, session)
	must(t, err)
	if !slices.Equal(got, entries) {
		t.Fatalf("edited memory %+v, want %+v", got, entries)
	}
	raw, err := os.ReadFile(path)
	must(t, err)
	oldLines, lines := bytes.Split(initial, []byte("\n")), bytes.Split(raw, []byte("\n"))
	if len(lines) != 4 || !bytes.Equal(lines[0], oldLines[0]) || !bytes.Equal(lines[2], oldLines[2]) || bytes.Contains(raw, []byte(original.Content)) {
		t.Fatalf("edited JSONL %q", raw)
	}
	var public map[string]string
	must(t, json.Unmarshal(lines[1], &public))
	if len(public) != 3 || public["agent"] != "user" || public["content"] != edit.Content || public["timestamp"] != original.Timestamp {
		t.Fatalf("edited native record: %v", public)
	}
	replay, err := s.Append(ctx, room, session, requests[1])
	must(t, err)
	if replay != entries[1] {
		t.Fatalf("append replay returned %+v", replay)
	}
	mismatch := edit
	mismatch.Content += "!"
	if _, err = s.Change(ctx, room, session, original.ID, "edit", mismatch); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("operation reuse: %v", err)
	}
	mismatch.RequestID = uuid.NewString()
	if _, err = s.Change(ctx, room, session, original.ID, "edit", mismatch); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("stale version: %v", err)
	}
	del := application.MemoryChangeRequest{RequestID: uuid.NewString(), ExpectedVersion: 2}
	removal, err := s.Change(ctx, room, session, original.ID, "delete", del)
	must(t, err)
	if removal.Status != "deleted" || removal.Version != 3 || len(removal.Digest) != 64 {
		t.Fatal(removal)
	}
	for _, op := range []struct {
		kind string
		req  application.MemoryChangeRequest
		want application.MemoryChangeReceipt
	}{{"edit", edit, receipt}, {"delete", del, removal}} {
		result, err := s.Change(ctx, room, session, original.ID, op.kind, op.req)
		must(t, err)
		if result != op.want {
			t.Fatalf("replay receipt: got %+v want %+v", result, op.want)
		}
	}
	if _, err = s.Append(ctx, room, session, requests[1]); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("deleted append replay: %v", err)
	}
	del.RequestID = uuid.NewString()
	if _, err = s.Change(ctx, room, session, original.ID, "delete", del); !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("missing entry: %v", err)
	}
	if _, err = s.Change(ctx, room, uuid.NewString(), original.ID, "delete", del); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("inactive session: %v", err)
	}
	raw, err = os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(raw, bytes.Join([][]byte{oldLines[0], oldLines[2], nil}, []byte("\n"))) {
		t.Fatalf("native JSONL after delete: %q", raw)
	}
	tail, err := s.Append(ctx, room, session, application.MemoryRequest{RequestID: uuid.NewString(), Content: "next"})
	must(t, err)
	got, err = s.List(ctx, room, session)
	must(t, err)
	if !slices.Equal(got, []application.MemoryEntry{entries[0], entries[2], tail}) {
		t.Fatalf("append after delete: %+v", got)
	}
}

func TestConcurrentSharedMemoryEditsAndAppend(t *testing.T) {
	f := newFixture(t)
	s := application.NewSessionMemoryService(f.rooms, f.projects, f.messages, sqlite.NewMemoryRepository(f.db))
	ctx := t.Context()
	room, session := f.room.ID, f.room.ActiveSessionID
	e, err := s.Append(ctx, room, session, application.MemoryRequest{RequestID: uuid.NewString(), Content: "original"})
	must(t, err)
	start := make(chan struct{})
	result := make(chan error, 2)
	for _, text := range []string{"first", "second"} {
		go func() {
			<-start
			_, err := s.Change(ctx, room, session, e.ID, "edit", application.MemoryChangeRequest{RequestID: uuid.NewString(), ExpectedVersion: 1, Content: text})
			result <- err
		}()
	}
	close(start)
	a, b := <-result, <-result
	if !((a == nil && errors.Is(b, chatroom.ErrConflict)) || (b == nil && errors.Is(a, chatroom.ErrConflict))) {
		t.Fatalf("concurrent edits: %v, %v", a, b)
	}
	add := application.MemoryRequest{RequestID: uuid.NewString(), Content: "trailer"}
	edit := application.MemoryChangeRequest{RequestID: uuid.NewString(), ExpectedVersion: 2, Content: "a longer replacement"}
	start = make(chan struct{})
	go func() { <-start; _, err := s.Append(ctx, room, session, add); result <- err }()
	go func() { <-start; _, err := s.Change(ctx, room, session, e.ID, "edit", edit); result <- err }()
	close(start)
	for range 2 {
		if err := <-result; err != nil && !errors.Is(err, chatroom.ErrConflict) {
			t.Fatal(err)
		}
	}
	_, err = s.Change(ctx, room, session, e.ID, "edit", edit)
	must(t, err)
	_, err = s.Append(ctx, room, session, add)
	must(t, err)
	got, err := s.List(ctx, room, session)
	must(t, err)
	if len(got) != 2 || got[0].Content != edit.Content || got[0].Version != 3 || got[1].ID != add.RequestID {
		t.Fatalf("concurrent append and edit: %+v", got)
	}
}

func TestSharedMemoryMissingIndexedFileIsPreserved(t *testing.T) {
	f := newFixture(t)
	repo := sqlite.NewMemoryRepository(f.db)
	room, session, root := f.room.ID, f.room.ActiveSessionID, f.project.RootPath
	req := uuid.NewString()
	_, err := repo.AppendMemory(t.Context(), root, room, session, req, application.MemoryEntry{Agent: "user", Content: "indexed"})
	must(t, err)
	file := filepath.Join(root, "docs", ".suxuan", session, "memory.jsonl")
	must(t, os.Rename(file, file+".saved"))
	if _, err = repo.ListMemory(t.Context(), root, room, session); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing journal: %v", err)
	}
	if _, err = os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recreated missing journal: %v", err)
	}
}
