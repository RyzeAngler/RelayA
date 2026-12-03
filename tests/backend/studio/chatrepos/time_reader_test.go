package chatrepos_test

import (
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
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

func TestAgentConfigurationRejectsLeadingDashModel(t *testing.T) {
	_, err := application.ValidateAgentConfiguration(application.AgentConfiguration{AgentType: agentruntime.Codex, Model: " --unsafe-flag"})
	if !errors.Is(err, application.ErrInvalidAgentConfiguration) {
		t.Fatalf("model argument injection accepted: %v", err)
	}
}
