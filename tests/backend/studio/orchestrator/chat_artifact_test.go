package orchestrator_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	store "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
)

func TestChatCapturesOnlyNewReportedFilesWithoutFailingReply(t *testing.T) {
	var dir string
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		for name, body := range map[string]string{"result one.json": "{}", "invalid.json": "broken", "scratch.json": "{}"} {
			if err := os.WriteFile(filepath.Join(r.WorkingDir, dir, name), []byte(body), 0600); err != nil {
				return err
			}
		}
		final := fmt.Sprintf("[result](%s/result%%20one.json)\n- %s/result one.json\n- %s/missing.json\n- %s/existing.json\n- %s/invalid.json", dir, dir, dir, dir, dir)
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: path.Join(dir, "scratch.json")}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed, FinalText: final})
	}}
	f := prepareDirectory(t, observer{}, false, driver)
	dir = path.Join("docs", ".suxuan", f.room.ActiveSessionID, f.agents[0].ArtifactDir)
	if err := os.MkdirAll(filepath.Join(f.root, dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.root, dir, "existing.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	run, err := f.o.SubmitRun(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "交付文件", MentionAll: true, DeliveryMode: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	turn := awaitRun(t, f, run.ID, "completed").Turns[0]
	if len(turn.Deliveries) != 1 || turn.Deliveries[0].Path != dir+"/result one.json" || turn.Deliveries[0].SHA256 == "" {
		t.Fatalf("receipts %+v", turn.Deliveries)
	}
	if len(turn.ReportedFiles) != 3 {
		t.Fatalf("validation errors %+v", turn.ReportedFiles)
	}
	for _, file := range turn.ReportedFiles {
		if file.Error == "" || !strings.HasPrefix(file.Path, dir+"/") {
			t.Fatalf("unexpected optional failure %+v", file)
		}
		if _, err := f.o.ArtifactAt(t.Context(), f.room.ID, run.ID, turn.ID, file.Path); !errors.Is(err, chatroom.ErrNotFound) {
			t.Fatalf("rejected path was accessible: %v", err)
		}
	}
	if _, err := f.o.ArtifactAt(t.Context(), f.room.ID, run.ID, turn.ID, dir+"/scratch.json"); !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("unreported file: %v", err)
	}
}

func TestHistoricalChatPreviewFromVerifiedMemory(t *testing.T) {
	var filename, body string
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native"}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed, FinalText: body})
	}}
	f := prepareDirectory(t, observer{}, false, driver)
	session := f.room.ActiveSessionID
	filename = path.Join("docs", ".suxuan", session, f.agents[0].ArtifactDir, "result.md")
	body = "已交付：`" + filename + "`"
	ctx := t.Context()
	graph, err := f.o.SubmitRun(ctx, f.room.ID, application.PostMessageRequest{ContentMarkdown: "总结", MentionAll: true, DeliveryMode: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	turn := awaitRun(t, f, graph.ID, "completed").Turns[0]
	// Restore the metadata layout of a pre-feature chat turn. Its body is
	// represented only by live_body_digest once a new store opens.
	db, err := sql.Open("sqlite", f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("DELETE FROM studio_reported_files WHERE turn_id=?", turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = f.runs.RestoreReportedFiles(ctx, f.room.ID, session); err != nil {
		t.Fatal(err)
	}
	fresh, err := f.runs.GetRun(ctx, graph.ID)
	if err != nil || len(fresh.Turns[0].ReportedFiles) != 0 {
		t.Fatalf("new chat incorrectly treated as legacy: %v", err)
	}
	if _, err = db.Exec("INSERT INTO studio_legacy_artifact_turns(turn_id) VALUES(?)", turn.ID); err != nil {
		t.Fatal(err)
	}
	rootFile := filepath.Join(f.root, filename)
	if err = os.WriteFile(rootFile, []byte("# current"), 0600); err != nil {
		t.Fatal(err)
	}
	mode, err := os.Stat(rootFile)
	if err != nil {
		t.Fatal(err)
	}
	cold, err := store.NewStudioStore(db, db)
	if err != nil {
		t.Fatal(err)
	}
	links := func(n int) {
		t.Helper()
		if err := cold.Runs.RestoreReportedFiles(ctx, f.room.ID, session); err != nil {
			t.Fatal(err)
		}
		got, err := cold.Runs.GetRun(ctx, graph.ID)
		if err != nil || len(got.Turns[0].ReportedFiles) != n {
			t.Fatalf("wanted %d historical files: %v %+v", n, err, got)
		}
	}
	links(0)
	if err = f.runs.RestoreReportedFiles(ctx, f.room.ID, session); err != nil {
		t.Fatal(err)
	}
	links(1) // A verified final reply still resident in the warm cache is sufficient.
	if _, err = db.Exec("DELETE FROM studio_reported_files WHERE turn_id=?", turn.ID); err != nil {
		t.Fatal(err)
	}
	memory := application.NewSessionMemoryService(f.rooms, f.projects, f.messages, cold.Memory)
	_, err = memory.Append(ctx, f.room.ID, session, application.MemoryRequest{RequestID: uuid.NewString(), Content: body})
	if err != nil {
		t.Fatal(err)
	}
	links(0) // An identical user-authored note cannot prove agent authorship.
	entry, err := memory.Append(ctx, f.room.ID, session, application.MemoryRequest{RequestID: uuid.NewString(), Content: body, SourceMessageID: turn.MessageID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE studio_memory_entries SET digest='altered' WHERE session_id=? AND request_id=?", session, entry.ID); err != nil {
		t.Fatal(err)
	}
	links(0)
	if _, err = db.Exec("UPDATE studio_memory_entries SET digest=(SELECT digest FROM studio_memory_appends WHERE session_id=? AND request_id=?) WHERE session_id=? AND request_id=?", session, entry.ID, session, entry.ID); err != nil {
		t.Fatal(err)
	}
	links(1)
	if _, err = db.Exec("DELETE FROM studio_reported_files WHERE turn_id=?", turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = memory.Change(ctx, f.room.ID, session, entry.ID, "delete", application.MemoryChangeRequest{RequestID: uuid.NewString(), ExpectedVersion: entry.Version}); err != nil {
		t.Fatal(err)
	}
	// The mutation must capture evidence even when no one viewed the old link.
	links(1)
	content, err := f.o.ArtifactAt(ctx, f.room.ID, graph.ID, turn.ID, filename)
	if err != nil || content != "# current" {
		t.Fatalf("preview %q: %v", content, err)
	}
	info, err := os.Stat(rootFile)
	if err != nil || info.Mode() != mode.Mode() {
		t.Fatalf("preview changed permissions: %v", err)
	}
	if _, err = f.o.ArtifactAt(ctx, f.room.ID, graph.ID, turn.ID, path.Join("docs", ".suxuan", session, "other", "result.md")); !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("unproven path accessible: %v", err)
	}
	// A receipt issued by another Turn in the same session remains authoritative.
	other, err := f.o.SubmitRun(ctx, f.room.ID, application.PostMessageRequest{ContentMarkdown: "另一回合", MentionAll: true, DeliveryMode: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	otherTurn := awaitRun(t, f, other.ID, "completed").Turns[0]
	original := "earlier published bytes"
	refs, err := json.Marshal([]chatroom.DeliveryRef{{Path: filename, Bytes: int64(len(original)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(original)))}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE turns SET deliveries=? WHERE id=?", string(refs), otherTurn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.o.ArtifactAt(ctx, f.room.ID, graph.ID, turn.ID, filename); !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("expected cross-turn receipt drift, got %v", err)
	}

}

func TestChatStreamAloneNeverAuthorizesHistoricalFile(t *testing.T) {
	var filename string
	driver := &fakeDriver{kind: agentruntime.Codex, run: func(_ context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
		if err := os.WriteFile(filepath.Join(r.WorkingDir, filename), []byte("{}"), 0600); err != nil {
			return err
		}
		return emitAll(emit, agentruntime.NormalizedStreamEvent{Type: agentruntime.SessionStarted, ProviderSessionID: "native"},
			agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: filename}, agentruntime.NormalizedStreamEvent{Type: agentruntime.Completed})
	}}
	f := prepareDirectory(t, observer{}, false, driver)
	filename = path.Join("docs", ".suxuan", f.room.ActiveSessionID, f.agents[0].ArtifactDir, "stream-only.json")
	graph, err := f.o.SubmitRun(t.Context(), f.room.ID, application.PostMessageRequest{ContentMarkdown: "普通问答", MentionAll: true, DeliveryMode: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	turn := awaitRun(t, f, graph.ID, "completed").Turns[0]
	rows, err := f.o.ListRuns(t.Context(), f.room.ID)
	if err != nil || len(rows) != 1 || len(rows[0].Turns[0].Deliveries) != 0 || len(rows[0].Turns[0].ReportedFiles) != 0 {
		t.Fatalf("unreported stream text acquired authority: %+v %v", rows, err)
	}
	if _, err := f.o.ArtifactAt(t.Context(), f.room.ID, graph.ID, turn.ID, filename); !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("unreported artifact err = %v", err)
	}
}
