package restapi_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
)

type delayedSummaryCleanup struct{ entered, cancelled, release, cleaned chan struct{} }

func (s delayedSummaryCleanup) GenerateSummary(ctx context.Context, _ application.SummaryRequest) (string, error) {
	close(s.entered)
	<-ctx.Done()
	close(s.cancelled)
	<-s.release
	close(s.cleaned)
	return "", ctx.Err()
}

func TestStudioRESTServeWaitsForSummaryCleanupAfterHTTPShutdownDeadline(t *testing.T) {
	summary := delayedSummaryCleanup{entered: make(chan struct{}), cancelled: make(chan struct{}), release: make(chan struct{}), cleaned: make(chan struct{})}
	var release sync.Once
	defer release.Do(func() { close(summary.release) })
	runtime, _ := runtimeFixtureStateWithSummary(t, 64, summary)
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := reservation.Addr().String()
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	server, err := restapi.New(restapi.Config{Address: address, Token: "secret", Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	// Existing route fixtures use a stable URL; use the actual server Host here.
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { r.Host = address; server.Handler().ServeHTTP(w, r) })
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	agent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"summary"}`, 201))
	agent.ProviderSessionID = "native-existing"
	if err := runtime.Workspace.UpdateRoomAgent(context.Background(), agent); err != nil {
		t.Fatal(err)
	}
	serveCtx, cancelServer := context.WithCancel(context.Background())
	defer cancelServer()
	served := make(chan error, 1)
	go func() { served <- server.Serve(serveCtx) }()
	client := &http.Client{Timeout: 12 * time.Second}
	deadline := time.Now().Add(2 * time.Second)
	for {
		request, err := http.NewRequest("GET", "http://"+address+"/api/studio/v1/health", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer secret")
		response, err := client.Do(request)
		if err == nil {
			closeErr := response.Body.Close()
			if closeErr != nil {
				t.Fatal(closeErr)
			}
			if response.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("Studio HTTP listener not ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	callerDone := make(chan struct{})
	go func() {
		defer close(callerDone)
		request, err := http.NewRequest("POST", "http://"+address+"/api/studio/v1/room-agents/"+agent.ID+"/new-session", nil)
		if err != nil {
			return
		}
		request.Header.Set("Authorization", "Bearer secret")
		response, err := client.Do(request)
		if err == nil {
			if closeErr := response.Body.Close(); closeErr != nil {
				t.Errorf("close HTTP response: %v", closeErr)
			}
		}
	}()
	select {
	case <-summary.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("summary handler did not start")
	}
	cancelServer()
	select {
	case <-summary.cancelled:
	case <-time.After(time.Second):
		t.Fatal("server context did not cancel summary driver")
	}
	// Force the real five-second HTTP Shutdown path. Cleanup stays gated so an
	// early Serve return would allow the owner to close SQLite while it is in use.
	select {
	case err := <-served:
		t.Fatalf("Serve returned before provider cleanup: %v", err)
	case <-time.After(5200 * time.Millisecond):
	}
	select {
	case <-callerDone:
	case <-time.After(time.Second):
		t.Fatal("HTTP Close did not terminate the overdue client connection")
	}
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", `{"content_markdown":"late arrival must not enter SQL"}`, 503)
	messages, err := runtime.Workspace.MessagesAfter(context.Background(), room.ID, 0)
	if err != nil || len(messages) != 0 {
		t.Fatalf("closing server admitted a new write: %+v %v", messages, err)
	}
	release.Do(func() { close(summary.release) })
	select {
	case err := <-served:
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Serve shutdown result: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after driver cleanup completed")
	}
	select {
	case <-summary.cleaned:
	default:
		t.Fatal("server returned before driver reported cleanup")
	}
}
