package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/suxuan/suxuan/src/backend/application"
)

func (s *Store) GetIdempotency(ctx context.Context, key string) (application.IdempotencyRecord, bool, error) {
	var value application.IdempotencyRecord
	var response, created string
	err := s.db.QueryRowContext(ctx, `SELECT key, method, path, request_hash, state, http_status, response_json, created_at FROM idempotency_keys WHERE key=?`, key).Scan(&value.Key, &value.Method, &value.Path, &value.RequestHash, &value.State, &value.HTTPStatus, &response, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return value, false, nil
	}
	if err != nil {
		return value, false, err
	}
	value.ResponseJSON = []byte(response)
	value.CreatedAt = parseTime(created)
	return value, true, nil
}

func (s *Store) BeginIdempotency(ctx context.Context, value application.IdempotencyRecord) (application.IdempotencyRecord, bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO idempotency_keys (key, method, path, request_hash, state, http_status, response_json, created_at) VALUES (?, ?, ?, ?, ?, 0, '', ?) ON CONFLICT(key) DO NOTHING`, value.Key, value.Method, value.Path, value.RequestHash, application.IdempotencyStateProcessing, formatTime(value.CreatedAt))
	if err != nil {
		return application.IdempotencyRecord{}, false, fmt.Errorf("begin idempotency key %s: %w", value.Key, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return application.IdempotencyRecord{}, false, fmt.Errorf("inspect idempotency key %s: %w", value.Key, err)
	}
	if affected == 1 {
		value.State = application.IdempotencyStateProcessing
		return value, true, nil
	}
	existing, found, err := s.GetIdempotency(ctx, value.Key)
	if err != nil {
		return application.IdempotencyRecord{}, false, err
	}
	if !found {
		return application.IdempotencyRecord{}, false, fmt.Errorf("idempotency key %s disappeared after conflict", value.Key)
	}
	return existing, false, nil
}

func (s *Store) CompleteIdempotency(ctx context.Context, value application.IdempotencyRecord) error {
	result, err := s.db.ExecContext(ctx, `UPDATE idempotency_keys SET state=?, http_status=?, response_json=? WHERE key=? AND state=?`, application.IdempotencyStateCompleted, value.HTTPStatus, string(value.ResponseJSON), value.Key, application.IdempotencyStateProcessing)
	if err != nil {
		return fmt.Errorf("complete idempotency key %s: %w", value.Key, err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("inspect completed idempotency key %s: %w", value.Key, err)
	}
	if affected != 1 {
		return fmt.Errorf("idempotency key %s was not processing", value.Key)
	}
	return nil
}

var _ application.IdempotencyRepository = (*Store)(nil)
