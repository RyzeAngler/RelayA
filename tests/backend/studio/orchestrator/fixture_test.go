package orchestrator_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sessionfiles"
	repo "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	connection "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

type fakeDriver struct {
	kind     agentruntime.AgentType
	readOnly bool
	run      func(context.Context, agentruntime.TurnRequest, func(agentruntime.NormalizedStreamEvent) error) error
}

func (d *fakeDriver) AgentType() agentruntime.AgentType { return d.kind }
func (d *fakeDriver) Describe(context.Context) (agentruntime.CatalogEntry, error) {
	return agentruntime.CatalogEntry{AgentType: d.kind, Available: true, Capabilities: agentruntime.AdapterCapabilities{ReadOnly: d.readOnly}}, nil
}
func (d *fakeDriver) RunTurn(ctx context.Context, r agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	return d.run(ctx, r, emit)
}

type fakeRegistry struct {
	drivers map[agentruntime.AgentType]application.StudioDriver
}

func (r fakeRegistry) Lookup(kind agentruntime.AgentType) (application.StudioDriver, error) {
	d := r.drivers[kind]
	if d == nil {
		return nil, errors.New("fixture driver missing")
	}
	return d, nil
}
func (r fakeRegistry) Catalog(context.Context) ([]agentruntime.CatalogEntry, error) {
	return []agentruntime.CatalogEntry{}, nil
}

type eventLog struct {
	mu       sync.Mutex
	values   []chatroom.RoomEvent
	failType string
}

func (e *eventLog) PublishRoomEvent(_ context.Context, event chatroom.RoomEvent) error {
	// Copy over the actual wire boundary, so assertions inspect immutable events.
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	var copy chatroom.RoomEvent
	if err := json.Unmarshal(encoded, &copy); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.failType == event.Type {
		return errors.New("fixture room event unavailable")
	}
	e.values = append(e.values, copy)
	return nil
}
func (e *eventLog) events() []chatroom.RoomEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]chatroom.RoomEvent(nil), e.values...)
}

type observer struct{ err error }

func (o observer) Observe(context.Context, application.TurnObservation) error { return o.err }

type clock struct{}

func (clock) Now() time.Time { return time.Now() }

type fixture struct {
	turnContext *application.TurnContextComposer
	runs        *repo.RunsRepository
	o           *application.RoomService
	rooms       *repo.RoomsRepository
	messages    *repo.MessagesRepository
	projects    *repo.ProjectsRepository
	events      *eventLog
	room        chatroom.Room
	project     chatroom.Project
	agents      []chatroom.RoomAgent
	root        string
	dbPath      string
	gate        *application.InMemoryRoomAgentGate
	consensus   *repo.ConsensusRepository
	rollover    *repo.RolloverRepository
}

func prepare(t *testing.T, drivers ...*fakeDriver) *fixture {
	return prepareObserved(t, observer{}, drivers...)
}
func prepareObserved(t *testing.T, obs application.TurnObserver, drivers ...*fakeDriver) *fixture {
	return prepareDirectory(t, obs, true, drivers...)
}

func prepareDirectory(t *testing.T, obs application.TurnObserver, withGit bool, drivers ...*fakeDriver) *fixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	if withGit {
		command := exec.Command("git", "-C", root, "init", "--quiet")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, output)
		}
	}
	dbPath := filepath.Join(t.TempDir(), "studio.db")
	db, err := connection.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	projects, err := repo.NewProjectsRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	rooms, err := repo.NewRoomsRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := repo.NewMessagesRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	project, err := projects.CreateProject(ctx, chatroom.Project{Name: "fixture", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	room, err := rooms.CreateRoom(ctx, chatroom.Room{ProjectID: project.ID, Title: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	agents := []chatroom.RoomAgent{}
	registry := fakeRegistry{drivers: make(map[agentruntime.AgentType]application.StudioDriver)}
	for index, driver := range drivers {
		registry.drivers[driver.kind] = driver
		agent, err := rooms.CreateRoomAgent(ctx, chatroom.RoomAgent{RoomID: room.ID, AgentType: driver.kind, DisplayName: fmt.Sprint(index)})
		if err != nil {
			t.Fatal(err)
		}
		agents = append(agents, agent)
	}
	consensus, err := repo.NewConsensusRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	rollover, err := repo.NewRolloverRepository(db)
	if err != nil {
		t.Fatal(err)
	}

	events := new(eventLog)
	gate := application.NewRoomAgentGate()
	composer, err := application.NewTurnContextComposer(consensus, rollover)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := repo.NewRunsRepository(db, db, messages)
	if err != nil {
		t.Fatal(err)
	}
	orchestrator, err := application.NewRoomService(application.RoomServiceConfig{Context: composer, Runs: runs, Files: sessionfiles.Store{}, WorkspaceLock: application.NewWorkspaceLock(), Projects: projects, Rooms: rooms, Messages: messages, Gate: gate, Drivers: registry, Git: gitinspect.New(), Events: events, Observer: obs, Clock: clock{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := orchestrator.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	})
	return &fixture{turnContext: composer, runs: runs, o: orchestrator, rooms: rooms, messages: messages, projects: projects, events: events, room: room, project: project, agents: agents, root: root, dbPath: dbPath, gate: gate, consensus: consensus, rollover: rollover}
}
func eventually(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition did not become true")
}
func (f *fixture) finished(t *testing.T, count int) []chatroom.RoomMessage {
	t.Helper()
	var messages []chatroom.RoomMessage
	eventually(t, func() bool {
		var err error
		messages, err = f.messages.MessagesAfter(context.Background(), f.room.ID, 0)
		if err != nil {
			return false
		}
		completed := 0
		for _, message := range messages {
			if message.SenderKind == "agent" && !message.InProgress() {
				completed++
			}
		}
		return completed == count
	})
	return messages
}
func emitAll(emit func(agentruntime.NormalizedStreamEvent) error, events ...agentruntime.NormalizedStreamEvent) error {
	for _, event := range events {
		if err := emit(event); err != nil {
			return err
		}
	}
	return nil
}
