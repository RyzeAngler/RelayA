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

type blockedSummary struct {
	entered chan struct{}
	release chan struct{}
}

func (s blockedSummary) GenerateSummary(ctx context.Context, _ application.SummaryRequest) (string, error) {
	close(s.entered)
	select {
	case <-s.release:
		return "completed handoff summary", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestStudioRESTDeleteDuringLongSummaryDoesNotBlockOtherProjectAgentMessages(t *testing.T) {
	summary := blockedSummary{entered: make(chan struct{}), release: make(chan struct{})}
	var release sync.Once
	defer release.Do(func() { close(summary.release) })
	runtime, _ := runtimeFixtureStateWithSummary(t, 64, summary)
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	firstProject, _ := httpProject(t, handler)
	firstRoom := httpRoom(t, handler, firstProject.ID)
	firstAgent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+firstRoom.ID+"/agents", `{"agent_type":"codex","display_name":"summarizing"}`, 201))
	firstAgent.ProviderSessionID = "existing-native-session"
	if err := runtime.Workspace.UpdateRoomAgent(context.Background(), firstAgent); err != nil {
		t.Fatal(err)
	}
	unrelatedEmpty, _ := httpProject(t, handler)
	otherProject, _ := httpProject(t, handler)
	otherRoom := httpRoom(t, handler, otherProject.ID)
	otherAgent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+otherRoom.ID+"/agents", `{"agent_type":"codex","display_name":"independent"}`, 201))
	summarized := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		summarized <- runtimeResponse(handler, "POST", "/room-agents/"+firstAgent.ID+"/new-session", "")
	}()
	select {
	case <-summary.entered:
	case <-time.After(time.Second):
		t.Fatal("summary did not enter provider operation")
	}
	requestRuntime(t, handler, "DELETE", "/projects/"+unrelatedEmpty.ID, "", 200)
	for _, path := range []string{"/projects/" + firstProject.ID, "/rooms/" + firstRoom.ID, "/room-agents/" + firstAgent.ID} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func(path string) { done <- runtimeResponse(handler, "DELETE", path, "") }(path)
		select {
		case response := <-done:
			if response.Code != 409 {
				t.Fatalf("busy deletion %s = %d %s", path, response.Code, response.Body.String())
			}
		case <-time.After(500 * time.Millisecond):
			t.Fatalf("deletion %s queued a global writer behind summary", path)
		}
	}
	posted := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		posted <- runtimeResponse(handler, "POST", "/rooms/"+otherRoom.ID+"/messages", jsonBody(t, map[string]any{"content_markdown": "independent pending work", "agent_ids": []string{otherAgent.ID}}))
	}()
	select {
	case response := <-posted:
		if response.Code != 201 {
			t.Fatalf("other project blocked: %d %s", response.Code, response.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("other project message waited for unrelated summary")
	}
	values := dataOf[struct {
		Messages []chatroom.RoomMessage `json:"messages"`
	}](t, requestRuntime(t, handler, "GET", "/rooms/"+otherRoom.ID+"/messages", "", 200))
	if len(values.Messages) == 0 || values.Messages[0].ContentMarkdown != "independent pending work" {
		t.Fatal("independent message was not persisted while summary was blocked")
	}
	release.Do(func() { close(summary.release) })
	select {
	case response := <-summarized:
		if response.Code != 200 {
			t.Fatalf("summary failed after busy deletion: %d %s", response.Code, response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("summary did not finish")
	}
}
