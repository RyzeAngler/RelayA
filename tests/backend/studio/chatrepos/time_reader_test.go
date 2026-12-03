package chatrepos_test

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
)

func TestPersistedTimesHaveFixedNanosecondsAndChronologicalSQLOrder(t *testing.T) {
	f := newFixture(t)
	repo, err := sqlite.NewUsageRepository(f.db)
	must(t, err)
	timestamp := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	for _, v := range []struct {
		id string
		at time.Time
	}{{"one", timestamp}, {"two", timestamp.Add(time.Nanosecond)}} {
		must(t, repo.SaveQuota(t.Context(), usage.QuotaPoolSnapshot{ID: v.id, Provider: "codex", PoolName: v.id, ObservedAt: v.at, ResetAt: &v.at}))
		must(t, repo.SaveUsage(t.Context(), usage.Record{ID: v.id, Provider: "codex", CreatedAt: v.at, Usage: usage.NormalizedUsage{Granularity: "single_request"}}))
	}
	rows, err := f.db.Query(`SELECT id,observed_at FROM quota_snapshots ORDER BY observed_at`)
	must(t, err)
	defer rows.Close()
	pattern := regexp.MustCompile(`\.\d{9}Z$`)
	for _, want := range []string{"one", "two"} {
		if !rows.Next() {
			t.Fatal("missing quota time")
		}
		var id, value string
		must(t, rows.Scan(&id, &value))
		if id != want || !pattern.MatchString(value) {
			t.Fatalf("time order/format id=%s value=%s want=%s", id, value, want)
		}
	}
	must(t, rows.Err())
	must(t, rows.Close())
	for _, query := range []string{`SELECT created_at FROM usage_records LIMIT 1`, `SELECT updated_at FROM projects LIMIT 1`, `SELECT updated_at FROM rooms LIMIT 1`, `SELECT updated_at FROM room_agents LIMIT 1`} {
		var value string
		must(t, f.db.QueryRow(query).Scan(&value))
		if !pattern.MatchString(value) {
			t.Fatalf("not fixed nanos: %s", value)
		}
	}
}

type fixedDiffReader struct{}

func (fixedDiffReader) ReadDiff(context.Context, string) (chatroom.GitDiff, error) {
	return chatroom.GitDiff{Diff: "read-only"}, nil
}
func TestApplicationStudioReaderUsesPortsAndOnlyCommittedMessages(t *testing.T) {
	f := newFixture(t)
	_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "committed"})
	must(t, err)
	_, err = f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "system", Status: "streaming", ContentMarkdown: "partial"})
	must(t, err)
	_, err = f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "goal", Title: "goal", Content: "confirmed"})
	must(t, err)
	reader, err := application.NewStudioReader(f.projects, f.rooms, f.messages, f.consensus, fixedDiffReader{})
	must(t, err)
	messages, err := reader.ReadMessages(t.Context(), f.room.ID, 0)
	must(t, err)
	if len(messages) != 1 || messages[0].ContentMarkdown != "committed" {
		t.Fatalf("uncommitted data exposed: %+v", messages)
	}
	items, err := reader.ReadConsensus(t.Context(), f.project.ID)
	must(t, err)
	if len(items) != 1 {
		t.Fatal("consensus missing")
	}
	diff, err := reader.ReadGitDiff(t.Context(), f.project.ID)
	must(t, err)
	if diff.Diff != "read-only" {
		t.Fatal("git port not called")
	}
	_, err = reader.ReadMessages(t.Context(), "missing", 0)
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("missing room hidden: %v", err)
	}
	if _, err := application.NewStudioReader(nil, f.rooms, f.messages, f.consensus, fixedDiffReader{}); err == nil {
		t.Fatal("missing reader dependency accepted")
	}
}
func TestAgentConfigurationRejectsLeadingDashModel(t *testing.T) {
	_, err := application.ValidateAgentConfiguration(application.AgentConfiguration{AgentType: agentruntime.Codex, Model: " --unsafe-flag"})
	if !errors.Is(err, application.ErrInvalidAgentConfiguration) {
		t.Fatalf("model argument injection accepted: %v", err)
	}
}
