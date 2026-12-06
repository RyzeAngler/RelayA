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

func validateSchema(ctx context.Context, actual map[string]string) error {
	matches, err := matchesSchema(ctx, actual, schema)
	if err != nil {
		return err
	}
	if !matches {
		return ErrIncompatibleSchema
	}
	return nil
}

func matchesSchema(ctx context.Context, actual map[string]string, ddl string) (bool, error) {
	expected, err := referenceSchema(ctx, ddl)
	return maps.Equal(actual, expected), err
}

func schemaObjects(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) (_ map[string]string, err error) {
	rows, err := db.QueryContext(ctx, `SELECT type, name, sql FROM main.sqlite_schema WHERE name NOT GLOB 'sqlite_*' ORDER BY type, name`)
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
