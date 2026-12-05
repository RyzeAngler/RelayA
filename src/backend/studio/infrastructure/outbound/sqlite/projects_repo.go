package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type ProjectsRepository struct{ repositoryDB }

func NewProjectsRepository(db *sql.DB) (*ProjectsRepository, error) {
	if db == nil {
		return nil, errors.New("studio projects database is required")
	}
	return &ProjectsRepository{repositoryDB: repositoryDB{db: db, reader: db}}, nil
}

const projectColumns = `id,name,root_path,git_branch,budget_limit_usd,created_at,updated_at,is_git_repo`

func (r *ProjectsRepository) ListProjects(ctx context.Context) (_ []chatroom.Project, err error) {
	rows, err := r.reader.QueryContext(ctx, "SELECT "+projectColumns+" FROM projects ORDER BY updated_at DESC,id")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	values := []chatroom.Project{}
	for rows.Next() {
		v, e := scanProject(rows)
		if e != nil {
			return nil, e
		}
		values = append(values, v)
	}
	return values, rows.Err()
}

func (r *ProjectsRepository) GetProject(ctx context.Context, id string) (chatroom.Project, error) {
	return scanProject(r.reader.QueryRowContext(ctx, "SELECT "+projectColumns+" FROM projects WHERE id=?", id))
}

func (r *ProjectsRepository) CreateProject(ctx context.Context, v chatroom.Project) (chatroom.Project, error) {
	root, err := canonicalProjectRoot(v.RootPath)
	if err != nil {
		return v, err
	}
	v.RootPath = root
	v.Name = strings.TrimSpace(v.Name)
	if v.Name == "" {
		v.Name = filepath.Base(root)
	}
	if v.BudgetLimitUSD < 0 {
		return v, fmt.Errorf("%w: negative budget", chatroom.ErrInvalidArgument)
	}
	if v.ID == "" {
		v.ID = uuid.NewString()
	}
	v.CreatedAt, v.UpdatedAt = time.Now().UTC(), time.Now().UTC()
	_, err = r.db.ExecContext(ctx, "INSERT INTO projects ("+projectColumns+") VALUES (?,?,?,?,?,?,?,?)",
		v.ID, v.Name, v.RootPath, v.GitBranch, v.BudgetLimitUSD, chatTime(v.CreatedAt), chatTime(v.UpdatedAt), v.IsGitRepo)
	return v, chatWriteError(err)
}

func (r *ProjectsRepository) DeleteProject(ctx context.Context, id string) error {
	return deleteIdle(ctx, r.db, "projects", "rooms.project_id", id)
}

func (r *ProjectsRepository) UpdateProject(ctx context.Context, v chatroom.Project) (chatroom.Project, error) {
	if strings.TrimSpace(v.Name) == "" || v.BudgetLimitUSD < 0 {
		return v, fmt.Errorf("%w: project name and nonnegative budget are required", chatroom.ErrInvalidArgument)
	}
	current, err := r.GetProject(ctx, v.ID)
	if err != nil {
		return v, err
	}
	if v.RootPath != "" && v.RootPath != current.RootPath {
		return v, fmt.Errorf("%w: project root is immutable", chatroom.ErrInvalidArgument)
	}
	current.Name, current.BudgetLimitUSD, current.UpdatedAt = v.Name, v.BudgetLimitUSD, time.Now().UTC()
	result, err := r.db.ExecContext(ctx, "UPDATE projects SET name=?,budget_limit_usd=?,updated_at=? WHERE id=?", current.Name, current.BudgetLimitUSD, chatTime(current.UpdatedAt), current.ID)
	return current, chatAffected(result, err)
}

func canonicalProjectRoot(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%w: project directory is required", chatroom.ErrInvalidArgument)
	}
	absolute, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("resolve project path: %w", err)
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("%w: resolve existing project directory: %w", chatroom.ErrInvalidArgument, err)
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: project must be an existing directory", chatroom.ErrInvalidArgument)
	}
	return canonical, nil
}

func scanProject(row rowScanner) (chatroom.Project, error) {
	var v chatroom.Project
	var created, updated string
	if err := row.Scan(&v.ID, &v.Name, &v.RootPath, &v.GitBranch, &v.BudgetLimitUSD, &created, &updated, &v.IsGitRepo); err != nil {
		return v, chatReadError(err)
	}
	var err error
	v.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return v, fmt.Errorf("decode project created_at: %w", err)
	}
	v.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated)
	return v, err
}

const persistedTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"

func chatTime(value time.Time) string { return value.UTC().Format(persistedTimeLayout) }

func chatReadError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return chatroom.ErrNotFound
	}
	return err
}

func chatWriteError(err error) error {
	if err == nil {
		return nil
	}
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		switch coded.Code() {
		case 1555, 2067:
			return fmt.Errorf("%w: %w", chatroom.ErrConflict, err)
		case 787:
			return fmt.Errorf("%w: referenced studio resource does not exist", chatroom.ErrNotFound)
		case 275, 1299:
			return fmt.Errorf("%w: %w", chatroom.ErrInvalidArgument, err)
		}
	}
	return err
}

func chatAffected(result sql.Result, err error) error {
	if err != nil {
		return chatWriteError(err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return chatroom.ErrNotFound
	}
	return nil
}

var _ application.ProjectStore = (*ProjectsRepository)(nil)
