package sqlite

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
	studiodb "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

const rewriteChild = "SUXUAN_TEST_REWRITE_PHASE"

// The child holds the real session lock and stops at each production durability
// boundary. Killing it also discards its SQLite connection and open descriptors.
func TestMemoryRewriteAfterProcessKill(t *testing.T) {
	if phase := os.Getenv(rewriteChild); phase != "" {
		runMemoryWriterChild(t, phase)
		return
	}
	for _, phase := range []string{"staged", "intent", "published", "confirmed"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			root, path := t.TempDir(), filepath.Join(t.TempDir(), "studio.db")
			db, err := studiodb.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			projects, err := NewProjectsRepository(db)
			if err != nil {
				t.Fatal(err)
			}
			project, err := projects.CreateProject(ctx, chatroom.Project{Name: "test", RootPath: root})
			if err != nil {
				t.Fatal(err)
			}
			rooms, err := NewRoomsRepository(db)
			if err != nil {
				t.Fatal(err)
			}
			room, err := rooms.CreateRoom(ctx, chatroom.Room{ProjectID: project.ID, Title: "test"})
			if err != nil {
				t.Fatal(err)
			}
			repo := NewMemoryRepository(db)
			session, item, op := room.ActiveSessionID, uuid.NewString(), uuid.NewString()
			if _, err = repo.AppendMemory(ctx, root, room.ID, session, item, application.MemoryEntry{Agent: "user", Content: "before"}); err != nil {
				t.Fatal(err)
			}
			child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMemoryRewriteAfterProcessKill$")
			child.Env = append(os.Environ(), rewriteChild+"="+phase, "SUXUAN_TEST_REWRITE_DB="+path, "SUXUAN_TEST_REWRITE_ROOT="+root, "SUXUAN_TEST_REWRITE_ROOM="+room.ID, "SUXUAN_TEST_REWRITE_SESSION="+session, "SUXUAN_TEST_REWRITE_ITEM="+item, "SUXUAN_TEST_REWRITE_OP="+op)
			child.Stderr = os.Stderr
			out, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			in, err := child.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			if err = child.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if child.ProcessState == nil {
					_ = child.Process.Kill()
					_ = child.Wait()
				}
			}()
			if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatalf("writer failed at %s: %q %v", phase, line, err)
			}
			if _, err := repo.AppendMemory(ctx, root, room.ID, session, uuid.NewString(), application.MemoryEntry{Agent: "user", Content: "busy"}); !errors.Is(err, chatroom.ErrConflict) {
				t.Fatalf("concurrent process appended: %v", err)
			}
			if err = child.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			if err = child.Wait(); err == nil {
				t.Fatal("writer exited without being killed")
			}

			reopened, err := studiodb.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			recovered := NewMemoryRepository(reopened)
			entries, err := recovered.ListMemory(ctx, root, room.ID, session)
			if err != nil || len(entries) != 1 {
				t.Fatalf("restart: %+v %v", entries, err)
			}
			want, revision := "after", 2
			if phase == "staged" {
				want, revision = "before", 1
			}
			if entries[0].Content != want || entries[0].Version != revision {
				t.Fatalf("restart entry %+v, want %s v%d", entries[0], want, revision)
			}
			receipt, err := recovered.ChangeMemory(ctx, root, room.ID, session, item, "edit", application.MemoryChangeRequest{RequestID: op, ExpectedVersion: 1, Content: "after"})
			if err != nil || receipt.Version != 2 || receipt.Status != "edited" {
				t.Fatalf("retry: %+v, %v", receipt, err)
			}
			native, err := os.ReadFile(filepath.Join(root, "docs", ".suxuan", session, "memory.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if lineHash(native) != receipt.Digest {
				t.Fatalf("native projection disagrees with commit %s", receipt.Digest)
			}
		})
	}
}

func runMemoryWriterChild(t *testing.T, phase string) {
	t.Helper()
	ctx := t.Context()
	root, room, session := os.Getenv("SUXUAN_TEST_REWRITE_ROOT"), os.Getenv("SUXUAN_TEST_REWRITE_ROOM"), os.Getenv("SUXUAN_TEST_REWRITE_SESSION")
	db, err := studiodb.Open(ctx, os.Getenv("SUXUAN_TEST_REWRITE_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewMemoryRepository(db)
	op := memoryRewrite{operation: os.Getenv("SUXUAN_TEST_REWRITE_OP"), entry: os.Getenv("SUXUAN_TEST_REWRITE_ITEM"), kind: "edit", revision: 1, requestDigest: lineHash([]byte("after"))}
	wait := func() error { fmt.Println("ready"); _, err := io.Copy(io.Discard, os.Stdin); return err }
	err = repo.withSession(ctx, root, room, session, func(dir *os.Root) error {
		source, err := repo.stageRewrite(ctx, dir, room, session, &op, "after")
		if err != nil {
			return err
		}
		if phase == "staged" {
			return wait()
		}
		if err = repo.registerRewrite(ctx, room, session, op, source); err != nil {
			return err
		}
		if phase == "intent" {
			return wait()
		}
		if err = sessionfiles.PublishMemory(dir, op.before, op.after); err != nil {
			return err
		}
		if phase == "published" {
			return wait()
		}
		if err = repo.publishRewrite(ctx, dir, session, op); err != nil {
			return err
		}
		return wait()
	})
	if err != nil {
		t.Fatal(err)
	}
}
