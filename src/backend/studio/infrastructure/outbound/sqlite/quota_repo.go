package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func (r *UsageRepository) SaveQuota(ctx context.Context, v usage.QuotaPoolSnapshot) error {
	var reset any
	if v.ResetAt != nil {
		reset = chatTime(*v.ResetAt)
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO quota_snapshots(id,provider,pool_name,remaining_percent,reset_at,stale,source_note,observed_at) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(provider,pool_name) DO UPDATE SET remaining_percent=excluded.remaining_percent,reset_at=excluded.reset_at,stale=excluded.stale,source_note=excluded.source_note,observed_at=excluded.observed_at`, v.ID, v.Provider, v.PoolName, v.RemainingPercent, reset, v.Stale, v.SourceNote, chatTime(v.ObservedAt))
	return err
}
func (r *UsageRepository) ListQuotas(ctx context.Context, provider string) (_ []usage.QuotaPoolSnapshot, err error) {
	query := `SELECT id,provider,pool_name,remaining_percent,reset_at,stale,source_note,observed_at FROM quota_snapshots`
	args := []any{}
	if provider != "" {
		query += " WHERE provider=?"
		args = append(args, provider)
	}
	query += " ORDER BY provider,pool_name"
	rows, err := r.reader.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []usage.QuotaPoolSnapshot{}
	for rows.Next() {
		v := usage.QuotaPoolSnapshot{}
		var remaining sql.NullFloat64
		var reset sql.NullString
		var observed string
		if err := rows.Scan(&v.ID, &v.Provider, &v.PoolName, &remaining, &reset, &v.Stale, &v.SourceNote, &observed); err != nil {
			return nil, err
		}
		if remaining.Valid {
			v.RemainingPercent = &remaining.Float64
		}
		if reset.Valid {
			value, err := time.Parse(time.RFC3339Nano, reset.String)
			if err != nil {
				return nil, err
			}
			v.ResetAt = &value
		}
		v.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
		if err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, rows.Err()
}
