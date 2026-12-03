package restapi_test

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
)

// Pause the real SQL read after the deletion collected its existing agents.
// All reads/writes still delegate to the actual SQLite repository.
type pausedAgentList struct {
	application.RoomStore
	listEntered   chan struct{}
	releaseList   chan struct{}
	createEntered chan struct{}
	once          sync.Once
	createOnce    sync.Once
}

func (s *pausedAgentList) ListRoomAgents(ctx context.Context, roomID string) ([]chatroom.RoomAgent, error) {
	values, err := s.RoomStore.ListRoomAgents(ctx, roomID)
	if err != nil {
		return nil, err
	}
	s.once.Do(func() {
		close(s.listEntered)
		select {
		case <-s.releaseList:
		case <-ctx.Done():
		}
	})
	return values, ctx.Err()
}
func (s *pausedAgentList) CreateRoomAgent(ctx context.Context, agent chatroom.RoomAgent) (chatroom.RoomAgent, error) {
	s.createOnce.Do(func() { close(s.createEntered) })
	return s.RoomStore.CreateRoomAgent(ctx, agent)
}

func TestStudioRESTProjectDeletionSerializesConcurrentAgentCreationBeforeQueueing(t *testing.T) {
	runtime := runtimeFixture(t)
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"existing"}`, 201)
	workspace, ok := runtime.Workspace.(*application.WorkspaceService)
	if !ok {
		t.Fatal("fixture must use actual workspace service")
	}
	boundary := &pausedAgentList{RoomStore: workspace.RoomStore, listEntered: make(chan struct{}), releaseList: make(chan struct{}), createEntered: make(chan struct{})}
	workspace.RoomStore = boundary
	var release sync.Once
	defer release.Do(func() { close(boundary.releaseList) })
	deleted := make(chan *httptest.ResponseRecorder, 1)
	go func() { deleted <- runtimeResponse(handler, "DELETE", "/projects/"+project.ID, "") }()
	select {
	case <-boundary.listEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("deletion did not reach agent snapshot boundary")
	}
	createStarted := make(chan struct{})
	created := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		close(createStarted)
		created <- runtimeResponse(handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"racing new agent"}`)
	}()
	<-createStarted
	select {
	case <-boundary.createEntered:
		t.Fatal("new agent entered SQL after deletion's agent snapshot but before removal")
	case <-time.After(50 * time.Millisecond):
	}
	release.Do(func() { close(boundary.releaseList) })
	select {
	case response := <-deleted:
		if response.Code != 200 {
			t.Fatalf("project removal: %d %s", response.Code, response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("deletion remained blocked")
	}
	select {
	case response := <-created:
		if response.Code != 404 {
			t.Fatalf("creation raced across project deletion: %d %s", response.Code, response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiting creation did not resume after deletion")
	}
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", `{"content_markdown":"cannot queue work in a deleted room","mention_all":true}`, 404)
}
