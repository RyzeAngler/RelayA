package sqlite

import (
	"context"
	"database/sql"
	"errors"

	"github.com/relaya/relaya/src/backend/application"
)

func (s *Store) GetIdempotency(ctx context.Context, key string) (application.IdempotencyRecord, bool, error) {
	var value application.IdempotencyRecord
	var response, created string
	err := s.db.QueryRowContext(ctx, `SELECT key, method, path, request_hash, http_status, response_json, created_at FROM idempotency_keys WHERE key=?`, key).Scan(&value.Key, &value.Method, &value.Path, &value.RequestHash, &value.HTTPStatus, &response, &created)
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

func (s *Store) PutIdempotency(ctx context.Context, value application.IdempotencyRecord) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO idempotency_keys (key, method, path, request_hash, http_status, response_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, value.Key, value.Method, value.Path, value.RequestHash, value.HTTPStatus, string(value.ResponseJSON), formatTime(value.CreatedAt))
	return err
}

var _ application.IdempotencyRepository = (*Store)(nil)
