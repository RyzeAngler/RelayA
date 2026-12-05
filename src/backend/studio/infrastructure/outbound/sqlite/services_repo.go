// Package sqlite persists Studio background-service configurations and state.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

// ServicesRepository consumes the independent studio.db connection.
type ServicesRepository struct{ repositoryDB }

func NewServicesRepository(db *sql.DB) (*ServicesRepository, error) {
	if db == nil {
		return nil, errors.New("studio services database is required")
	}
	return &ServicesRepository{repositoryDB: repositoryDB{db: db, reader: db}}, nil
}

const serviceColumns = `id, name, command, args_json, working_dir, port_hint,
status, pid, pgid, started_at, last_error, updated_at`

func (s *ServicesRepository) List(ctx context.Context) (_ []agentruntime.BackgroundService, err error) {
	rows, err := s.reader.QueryContext(ctx, "SELECT "+serviceColumns+" FROM background_services ORDER BY name, id")
	if err != nil {
		return nil, fmt.Errorf("list background services: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []agentruntime.BackgroundService{}
	for rows.Next() {
		value, scanErr := scanService(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate background services: %w", err)
	}
	return values, nil
}

func (s *ServicesRepository) Get(ctx context.Context, id string) (agentruntime.BackgroundService, error) {
	value, err := scanService(s.reader.QueryRowContext(ctx, "SELECT "+serviceColumns+" FROM background_services WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return value, fmt.Errorf("%w: %s", agentruntime.ErrBackgroundServiceNotFound, id)
	}
	return value, err
}

func (s *ServicesRepository) Save(ctx context.Context, value agentruntime.BackgroundService) error {
	args := value.Args
	if args == nil {
		args = []string{}
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return fmt.Errorf("encode background service arguments: %w", err)
	}
	var started any
	if value.StartedAt != nil {
		started = chatTime(*value.StartedAt)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO background_services (`+serviceColumns+`)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET
name=excluded.name, command=excluded.command, args_json=excluded.args_json,
working_dir=excluded.working_dir, port_hint=excluded.port_hint,
status=excluded.status, pid=excluded.pid, pgid=excluded.pgid,
started_at=excluded.started_at, last_error=excluded.last_error, updated_at=excluded.updated_at`,
		value.ID, value.Name, value.Command, string(encoded), value.WorkingDir, value.PortHint,
		value.Status, value.PID, value.PGID, started, value.LastError, chatTime(value.UpdatedAt))
	if err == nil {
		return nil
	}
	var sqliteError interface{ Code() int }
	if errors.As(err, &sqliteError) && sqliteError.Code() == 2067 {
		return fmt.Errorf("%w: service name already exists", agentruntime.ErrBackgroundServiceConflict)
	}
	return fmt.Errorf("save background service: %w", err)
}

func (s *ServicesRepository) Delete(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM background_services WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete background service: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("count deleted background services: %w", err)
	}
	if count == 0 {
		return fmt.Errorf("%w: %s", agentruntime.ErrBackgroundServiceNotFound, id)
	}
	return nil
}

type rowScanner interface{ Scan(...any) error }

func scanService(row rowScanner) (agentruntime.BackgroundService, error) {
	value := agentruntime.BackgroundService{}
	var args, updated string
	var started sql.NullString
	err := row.Scan(&value.ID, &value.Name, &value.Command, &args, &value.WorkingDir, &value.PortHint,
		&value.Status, &value.PID, &value.PGID, &started, &value.LastError, &updated)
	if err != nil {
		return value, fmt.Errorf("scan background service: %w", err)
	}
	if err := json.Unmarshal([]byte(args), &value.Args); err != nil {
		return value, fmt.Errorf("decode stored service arguments: %w", err)
	}
	if value.Args == nil {
		value.Args = []string{}
	}
	value.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	if err != nil {
		return value, fmt.Errorf("decode service updated_at: %w", err)
	}
	if started.Valid {
		timestamp, err := time.Parse(time.RFC3339Nano, started.String)
		if err != nil {
			return value, fmt.Errorf("decode service started_at: %w", err)
		}
		value.StartedAt = &timestamp
	}
	return value, nil
}

var _ application.BackgroundServiceStore = (*ServicesRepository)(nil)
