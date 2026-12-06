package restapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/studioevent"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
)

func TestStudioSSERoomMessagePayloadCarriesProjectRoomAndCommittedMessage(t *testing.T) {
	server := newServer(t, nil)
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	httpServer := httptest.NewServer(handler)
	defer httpServer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, "GET", httpServer.URL+"/api/studio/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "127.0.0.1:19199"
	request.Header.Set("Authorization", "Bearer secret")
	response, err := httpServer.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	heartbeat := readSSEBlock(t, reader)
	if !strings.Contains(heartbeat, "heartbeat") {
		t.Fatalf("missing heartbeat: %s", heartbeat)
	}
	message := dataOf[struct {
		ID  string `json:"id"`
		Seq int64  `json:"seq"`
	}](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", `{"content_markdown":"SSE room message"}`, 201))
	runBlock := readSSEBlock(t, reader)
	if !strings.Contains(runBlock, "event: run.created\n") || !strings.Contains(runBlock, `"trigger_msg_id":"`+message.ID+`"`) {
		t.Fatalf("missing run for message: %s", runBlock)
	}
	block := readSSEBlock(t, reader)
	if !strings.Contains(block, "event: message.created\n") {
		t.Fatalf("wrong event: %s", block)
	}
	var event studioevent.Event
	for _, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(line, "data: ") {
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil {
				t.Fatal(err)
			}
		}
	}
	if event.ID == "" || event.ProjectID != project.ID || event.RoomID != room.ID || event.Message == nil || event.Message.ID != message.ID || event.Message.Seq != message.Seq || event.Message.Status != "completed" {
		t.Fatalf("incomplete room event: %+v", event)
	}
}
func readSSEBlock(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	var block strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		block.WriteString(line)
		if line == "\n" {
			return block.String()
		}
	}
}

type pausedSSEWriter struct {
	*httptest.ResponseRecorder
	once   sync.Once
	count  int
	paused chan struct{}
	ready  chan struct{}
	resume chan struct{}
}

func (w *pausedSSEWriter) SetWriteDeadline(time.Time) error { return nil }
func (w *pausedSSEWriter) Flush() {
	w.count++
	if w.count == 1 {
		close(w.ready)
	}
	if w.count == 2 {
		w.once.Do(func() { close(w.paused) })
		<-w.resume
	}
	w.ResponseRecorder.Flush()
}
func TestStudioSSERoomStreamResetKeepsAlreadyCommittedMessagesAvailable(t *testing.T) {
	runtime := runtimeFixtureWithCapacity(t, 1)
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request := httptest.NewRequest("GET", "http://127.0.0.1:19199/api/studio/v1/events", nil).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer secret")
	writer := &pausedSSEWriter{ResponseRecorder: httptest.NewRecorder(), paused: make(chan struct{}), ready: make(chan struct{}), resume: make(chan struct{})}
	var release sync.Once
	defer release.Do(func() { close(writer.resume) })
	done := make(chan struct{})
	go func() { handler.ServeHTTP(writer, request); close(done) }()
	select {
	case <-writer.ready:
	case <-ctx.Done():
		t.Fatal("SSE heartbeat not flushed")
	}
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", `{"content_markdown":"first"}`, 201)
	select {
	case <-writer.paused:
	case <-ctx.Done():
		t.Fatal("SSE did not pause after first message")
	}
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", `{"content_markdown":"second"}`, 201)
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", `{"content_markdown":"third"}`, 201)
	release.Do(func() { close(writer.resume) })
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("overflow viewer did not disconnect")
	}
	if !strings.Contains(writer.Body.String(), "event: stream_reset\n") {
		t.Fatalf("overflow reset missing: %s", writer.Body.String())
	}
	listed := dataOf[struct {
		Messages []struct {
			Status string `json:"status"`
		} `json:"messages"`
	}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/messages", "", 200))
	if len(listed.Messages) != 3 {
		t.Fatalf("SSE reset lost durable messages: %+v", listed)
	}
	for _, message := range listed.Messages {
		if message.Status != "completed" {
			t.Fatal("slow viewer changed committed message status")
		}
	}
}
