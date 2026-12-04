package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
)

// Compare every table/index DDL, including constraints and column defaults.
// Merely checking column names would accept an incomplete or weakened schema.
func referenceSchema(ctx context.Context, ddl string) (_ map[string]string, err error) {
	reference, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("open studio reference schema: %w", err)
	}
	reference.SetMaxOpenConns(1)
	defer func() { err = errors.Join(err, reference.Close()) }()
	if _, err := reference.ExecContext(ctx, ddl); err != nil {
		return nil, fmt.Errorf("build studio reference schema: %w", err)
	}
	expected, err := schemaObjects(ctx, reference)
	if err != nil {
		return nil, fmt.Errorf("inspect studio reference schema: %w", err)
	}
	return expected, nil
}

var errSessionMigration = errors.New("studio file-session metadata migration required")

func validateSchema(ctx context.Context, actual map[string]string) error {
	expected, err := referenceSchema(ctx, schema+sessionFilesSchema)
	if err != nil {
		return err
	}
	if !maps.Equal(actual, expected) {
		old, err := referenceSchema(ctx, schema)
		if err != nil {
			return err
		}
		if maps.Equal(actual, old) {
			return errSessionMigration
		}
		return ErrIncompatibleSchema
	}
	return nil
}

func schemaObjects(ctx context.Context, db *sql.DB) (_ map[string]string, err error) {
	rows, err := db.QueryContext(ctx, `SELECT type, name, sql FROM sqlite_master WHERE name NOT GLOB 'sqlite_*' ORDER BY type, name`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	result := make(map[string]string)
	for rows.Next() {
		var kind, name string
		var ddl sql.NullString
		if err := rows.Scan(&kind, &name, &ddl); err != nil {
			return nil, err
		}
		result[kind+":"+name] = ddl.String
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
