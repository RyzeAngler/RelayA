package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

type UsageRepository struct{ repositoryDB }

func NewUsageRepository(db *sql.DB) (*UsageRepository, error) {
	if db == nil {
		return nil, errors.New("usage database is required")
	}
	return &UsageRepository{repositoryDB: repositoryDB{db: db, reader: db}}, nil
}
func (r *UsageRepository) HasUsage(ctx context.Context, id string) (bool, error) {
	var exists bool
	err := r.reader.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM usage_records WHERE id=?)", id).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check usage event identity: %w", err)
	}
	return exists, nil
}
func (r *UsageRepository) SaveUsage(ctx context.Context, v usage.Record) (err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = rollbackError(tx, err)
		}
	}()
	u := v.Usage
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_records
(id,execution_id,project_id,room_id,room_agent_id,message_id,provider,model,data_source,usage_granularity,
uncached_input_tokens,cached_input_tokens,cache_write_tokens,output_tokens,reasoning_tokens,last_request_context_tokens,pricing_kind,latency_ms,ttft_ms,created_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		v.ID, v.ExecutionID, v.ProjectID, v.RoomID, v.RoomAgentID, nullString(v.MessageID), v.Provider, v.Model, "cli_stream", u.Granularity, u.UncachedInputTokens, u.CachedInputTokens, u.CacheWriteTokens, u.OutputTokens, u.ReasoningTokens, u.Context.Tokens, "unknown", v.LatencyMS, v.TTFTMS, chatTime(v.CreatedAt))
	if err != nil {
		return fmt.Errorf("save usage record: %w", err)
	}
	_, err = tx.ExecContext(ctx, `UPDATE usage_capability_events SET usage_record_id=? WHERE usage_record_id IS NULL AND id LIKE ? ESCAPE '\'`, v.ID, escapeLike(v.ExecutionID+"/cap/")+"%")
	if err != nil {
		return fmt.Errorf("link usage capabilities: %w", err)
	}
	return tx.Commit()
}
func (r *UsageRepository) SaveCapability(ctx context.Context, projectID string, v usage.CapabilityUsageItem) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO usage_capability_events
(id,project_id,agent_type,room_agent_id,capability_kind,server_or_namespace,name,call_count,duration_ms,estimated_tokens,created_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET duration_ms=MAX(duration_ms,excluded.duration_ms)`, v.ID, projectID, v.AgentType, v.RoomAgentID, v.CapabilityKind, v.ServerOrNamespace, v.Name, v.CallCount, v.DurationMS, v.EstimatedTokens, chatTime(v.CreatedAt))
	if err != nil {
		return fmt.Errorf("save capability event: %w", err)
	}
	return nil
}
func (r *UsageRepository) CumulativeUsage(ctx context.Context, prefix string) (usage.Counters, error) {
	v := usage.Counters{}
	// Reconstruct the provider's native counters before calculating another delta.
	// Antigravity input excludes cache reads; OpenAI and DeepSeek input includes them.
	err := r.reader.QueryRowContext(ctx, `SELECT
COALESCE(SUM(CASE WHEN provider='antigravity' THEN uncached_input_tokens ELSE uncached_input_tokens+cached_input_tokens END),0),
COALESCE(SUM(cached_input_tokens),0),COALESCE(SUM(cache_write_tokens),0),COALESCE(SUM(output_tokens),0),COALESCE(SUM(reasoning_tokens),0)
FROM usage_records WHERE execution_id LIKE ? ESCAPE '\'`, escapeLike(prefix)+"%").Scan(&v.Input, &v.Cached, &v.CacheWrite, &v.Output, &v.Reasoning)
	return v, err
}
func (r *UsageRepository) AggregateUsage(ctx context.Context, filter usage.Filter) (usage.Aggregate, error) {
	where, args := usageWhere(filter, "provider")
	v := usage.Aggregate{}
	var latency, ttft sql.NullFloat64
	err := r.reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(uncached_input_tokens),0),COALESCE(SUM(cached_input_tokens),0),COALESCE(SUM(cache_write_tokens),0),COALESCE(SUM(output_tokens),0),COALESCE(SUM(reasoning_tokens),0),COUNT(*),AVG(NULLIF(latency_ms,0)),AVG(NULLIF(ttft_ms,0)),CASE WHEN COUNT(DISTINCT usage_granularity)>1 THEN 'mixed' ELSE COALESCE(MIN(usage_granularity),'unknown') END FROM usage_records`+where, args...).Scan(&v.UncachedInputTokens, &v.CachedInputTokens, &v.CacheWriteTokens, &v.OutputTokens, &v.ReasoningTokens, &v.Requests, &latency, &ttft, &v.Granularity)
	if err != nil {
		return v, fmt.Errorf("aggregate usage: %w", err)
	}
	if latency.Valid {
		v.LatencyMS = &latency.Float64
	}
	if ttft.Valid {
		v.TTFTMS = &ttft.Float64
	}
	return v, nil
}
func (r *UsageRepository) ListCapabilities(ctx context.Context, filter usage.Filter) (_ []usage.CapabilityUsageItem, err error) {
	where, args := usageWhere(filter, "agent_type")
	if filter.Kind != "" {
		where += " AND capability_kind=?"
		args = append(args, filter.Kind)
	}
	rows, err := r.reader.QueryContext(ctx, `SELECT MIN(id),agent_type,room_agent_id,capability_kind,server_or_namespace,name,SUM(call_count),SUM(duration_ms),SUM(estimated_tokens),MAX(created_at) FROM usage_capability_events`+where+` GROUP BY agent_type,room_agent_id,capability_kind,server_or_namespace,name ORDER BY SUM(call_count) DESC,name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []usage.CapabilityUsageItem{}
	for rows.Next() {
		v := usage.CapabilityUsageItem{}
		var created string
		if err := rows.Scan(&v.ID, &v.AgentType, &v.RoomAgentID, &v.CapabilityKind, &v.ServerOrNamespace, &v.Name, &v.CallCount, &v.DurationMS, &v.EstimatedTokens, &created); err != nil {
			return nil, err
		}
		v.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		v.EstimatedTokensKnown = v.EstimatedTokens > 0
		values = append(values, v)
	}
	return values, rows.Err()
}
func usageWhere(f usage.Filter, agentColumn string) (string, []any) {
	where := " WHERE " + agentColumn + "=?"
	args := []any{f.AgentType}
	if f.ProjectID != "" {
		where += " AND project_id=?"
		args = append(args, f.ProjectID)
	}
	if f.RoomAgentID != "" {
		where += " AND room_agent_id=?"
		args = append(args, f.RoomAgentID)
	}
	return where, args
}
func escapeLike(value string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(value)
}
func nullString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

var _ application.UsageStore = (*UsageRepository)(nil)

func (r *UsageRepository) HistoricalAgentTypes(ctx context.Context) ([]string, error) {
	rows, err := r.reader.QueryContext(ctx, `SELECT agent_type FROM room_agents UNION SELECT provider FROM usage_records UNION SELECT agent_type FROM usage_capability_events UNION SELECT provider FROM quota_snapshots`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var types []string
	for rows.Next() {
		var kind string
		if err := rows.Scan(&kind); err != nil {
			return nil, err
		}
		types = append(types, kind)
	}
	return types, rows.Err()
}
