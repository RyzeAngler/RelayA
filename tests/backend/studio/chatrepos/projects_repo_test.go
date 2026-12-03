package chatrepos_test

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	studiodb "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

type fixture struct {
	db        *sql.DB
	projects  *sqlite.ProjectsRepository
	rooms     *sqlite.RoomsRepository
	messages  *sqlite.MessagesRepository
	consensus *sqlite.ConsensusRepository
	rollovers *sqlite.RolloverRepository
	project   chatroom.Project
	room      chatroom.Room
	agent     chatroom.RoomAgent
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := studiodb.Open(t.Context(), filepath.Join(t.TempDir(), "studio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	f := &fixture{db: db}
	f.projects, err = sqlite.NewProjectsRepository(db)
	must(t, err)
	f.rooms, err = sqlite.NewRoomsRepository(db)
	must(t, err)
	f.messages, err = sqlite.NewMessagesRepository(db)
	must(t, err)
	f.consensus, err = sqlite.NewConsensusRepository(db)
	must(t, err)
	f.rollovers, err = sqlite.NewRolloverRepository(db)
	must(t, err)
	f.project, err = f.projects.CreateProject(t.Context(), chatroom.Project{Name: "Project", RootPath: t.TempDir()})
	must(t, err)
	f.room, err = f.rooms.CreateRoom(t.Context(), chatroom.Room{ProjectID: f.project.ID, Title: "Room", MaxHandoffHops: 2})
	must(t, err)
	f.agent, err = f.rooms.CreateRoomAgent(t.Context(), chatroom.RoomAgent{RoomID: f.room.ID, AgentType: agentruntime.Codex, DisplayName: "Codex"})
	must(t, err)
	return f
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestProjectsCanonicalizeExistingDirectoriesAndRejectDuplicates(t *testing.T) {
	f := newFixture(t)
	alias := filepath.Join(t.TempDir(), "alias")
	must(t, os.Symlink(f.project.RootPath, alias))
	_, err := f.projects.CreateProject(t.Context(), chatroom.Project{Name: "Duplicate", RootPath: alias})
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("symlink alias bypassed root uniqueness: %v", err)
	}
	got, err := f.projects.GetProject(t.Context(), f.project.ID)
	must(t, err)
	canonical, err := filepath.EvalSymlinks(f.project.RootPath)
	must(t, err)
	if got.RootPath != canonical {
		t.Fatalf("stored root = %s, want %s", got.RootPath, canonical)
	}
	list, err := f.projects.ListProjects(t.Context())
	must(t, err)
	if len(list) != 1 || list[0].ID != got.ID {
		t.Fatalf("projects = %+v", list)
	}
}

func TestProjectsRejectInvalidRootAndDeleteCascadesChatState(t *testing.T) {
	f := newFixture(t)
	file := filepath.Join(t.TempDir(), "file")
	must(t, os.WriteFile(file, []byte("data"), 0o600))
	for _, root := range []string{"", file, filepath.Join(t.TempDir(), "missing")} {
		_, err := f.projects.CreateProject(t.Context(), chatroom.Project{RootPath: root})
		if !errors.Is(err, chatroom.ErrInvalidArgument) {
			t.Fatalf("invalid root %q: %v", root, err)
		}
	}
	_, err := f.messages.AppendMessage(t.Context(), chatroom.RoomMessage{RoomID: f.room.ID, SenderKind: "user", ContentMarkdown: "hello"})
	must(t, err)
	must(t, f.projects.DeleteProject(t.Context(), f.project.ID))
	_, err = f.rooms.GetRoom(t.Context(), f.room.ID)
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("orphan room: %v", err)
	}
	_, err = f.rooms.GetRoomAgent(t.Context(), f.agent.ID)
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("orphan agent: %v", err)
	}
	values, err := f.messages.MessagesAfter(t.Context(), f.room.ID, 0)
	must(t, err)
	if len(values) != 0 {
		t.Fatal("project deletion left room messages")
	}
}

func TestRoomsAndAgentsPersistIdentityAndContextState(t *testing.T) {
	f := newFixture(t)
	agent := f.agent
	agent.ProviderSessionID = "native-fixed"
	agent.LastSyncedSeq = 17
	agent.NativeStorageHint = "native/sessions"
	agent.TurnStatus = "error"
	agent.LastError = "provider unavailable"
	agent.ContextOccupancyStatus = "exact"
	agent.LastContextTokens = 42
	must(t, f.rooms.UpdateRoomAgent(t.Context(), agent))
	got, err := f.rooms.GetRoomAgent(t.Context(), agent.ID)
	must(t, err)
	if got.ProviderSessionID != agent.ProviderSessionID || got.LastSyncedSeq != 17 || got.LastError != agent.LastError || got.LastContextTokens != 42 {
		t.Fatalf("agent state lost: %+v", got)
	}
	agents, err := f.rooms.ListRoomAgents(t.Context(), f.room.ID)
	must(t, err)
	rooms, err := f.rooms.ListRooms(t.Context(), f.project.ID)
	must(t, err)
	if len(agents) != 1 || len(rooms) != 1 || rooms[0].MaxHandoffHops != 2 {
		t.Fatalf("room/agents = %+v %+v", rooms, agents)
	}
	must(t, f.rooms.DeleteRoom(t.Context(), f.room.ID))
	_, err = f.rooms.GetRoomAgent(t.Context(), agent.ID)
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("room delete did not cascade agent: %v", err)
	}
}
