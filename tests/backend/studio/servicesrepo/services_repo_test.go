package servicesrepo_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	servicesqlite "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

func fixture(t *testing.T) (*sql.DB, *servicesqlite.ServicesRepository) {
	t.Helper()
	db, err := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "studio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	repo, err := servicesqlite.NewServicesRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	return db, repo
}
func TestServicesRepositoryRoundTripAndStateUpdate(t *testing.T) {
	_, repo := fixture(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	value := agentruntime.BackgroundService{ID: "service-1", Name: "后台测试", Command: "node", Args: []string{"space argument", "literal;$()"}, WorkingDir: t.TempDir(), Status: "stopped", UpdatedAt: now}
	if err := repo.Save(ctx, value); err != nil {
		t.Fatal(err)
	}
	stored, err := repo.Get(ctx, value.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored, value) {
		t.Fatalf("round trip=%+v want %+v", stored, value)
	}
	value.Status, value.PID, value.PGID, value.StartedAt = "running", 123, 123, &now
	if err := repo.Save(ctx, value); err != nil {
		t.Fatal(err)
	}
	list, err := repo.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !reflect.DeepEqual(list[0], value) {
		t.Fatalf("updated list=%+v", list)
	}
	if err := repo.Delete(ctx, value.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, value.ID); !errors.Is(err, agentruntime.ErrBackgroundServiceNotFound) {
		t.Fatalf("notfound=%v", err)
	}
	if err := repo.Delete(ctx, value.ID); !errors.Is(err, agentruntime.ErrBackgroundServiceNotFound) {
		t.Fatalf("delete notfound=%v", err)
	}
	list, err = repo.List(ctx)
	if err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty list=%v err=%v", list, err)
	}
}
func TestServicesRepositoryRejectsConflictCorruptArgumentsAndCancelledQueries(t *testing.T) {
	db, repo := fixture(t)
	ctx := t.Context()
	value := agentruntime.BackgroundService{ID: "first", Name: "same-name", Command: "test", Status: "stopped", UpdatedAt: time.Now().UTC()}
	if err := repo.Save(ctx, value); err != nil {
		t.Fatal(err)
	}
	value.ID = "second"
	if err := repo.Save(ctx, value); !errors.Is(err, agentruntime.ErrBackgroundServiceConflict) {
		t.Fatalf("name conflict=%v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE background_services SET args_json = 'invalid' WHERE id = 'first'`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, "first"); err == nil {
		t.Fatal("corrupt arguments silently accepted")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repo.List(cancelled); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled query=%v", err)
	}
	if _, err := servicesqlite.NewServicesRepository(nil); err == nil {
		t.Fatal("nil database accepted")
	}
}
