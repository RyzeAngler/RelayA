package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Compare every table/index DDL, including constraints and column defaults.
// Merely checking column names would accept an incomplete or weakened schema.
func referenceSchema(ctx context.Context) (_ map[string]string, err error) {
	reference, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, fmt.Errorf("open studio reference schema: %w", err)
	}
	reference.SetMaxOpenConns(1)
	defer func() { err = errors.Join(err, reference.Close()) }()
	if _, err := reference.ExecContext(ctx, schema); err != nil {
		return nil, fmt.Errorf("build studio reference schema: %w", err)
	}
	expected, err := schemaObjects(ctx, reference)
	if err != nil {
		return nil, fmt.Errorf("inspect studio reference schema: %w", err)
	}
	return expected, nil
}

type schemaQueryer interface {
	QueryContext(context.Context, string, ...interface{}) (*sql.Rows, error)
}

func schemaObjects(ctx context.Context, db schemaQueryer) (_ map[string]string, err error) {
	rows, err := db.QueryContext(ctx, `SELECT type, name, sql FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name`)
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
		result[kind+":"+name] = strings.Join(strings.Fields(ddl.String), " ")
		if kind+":"+name == projectTable {
			result[projectTable] = strings.ReplaceAll(result[projectTable], " ,", ",")
			result[projectTable] = strings.Replace(result[projectTable], gitRepoColumn+")", gitRepoColumn+" )", 1)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
