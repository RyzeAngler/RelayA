//go:build unix

package restapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func readService(t *testing.T, response *httptest.ResponseRecorder) agentruntime.BackgroundService {
	t.Helper()
	var envelope struct {
		Data agentruntime.BackgroundService `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Data
}
func TestStudioRESTBackgroundServiceRealProcessLifecycle(t *testing.T) {
	handler := newServer(t, nil).Handler()
	requestRuntime(t, handler, "GET", "/agents/catalog", "", 200)
	created := readService(t, requestRuntime(t, handler, "POST", "/background-services", `{"name":"API daemon","command":"sh","args":["-c","sleep 60 & wait"]}`, 201))
	if created.ID == "" || created.Status != "stopped" {
		t.Fatalf("created=%+v", created)
	}
	requestRuntime(t, handler, "POST", "/background-services", `{"name":"API daemon","command":"sh"}`, 409)
	started := readService(t, requestRuntime(t, handler, "POST", "/background-services/"+created.ID+"/start", "", 200))
	if started.Status != "running" || started.PID < 1 {
		t.Fatalf("started=%+v", started)
	}
	restarted := readService(t, requestRuntime(t, handler, "POST", "/background-services/"+created.ID+"/restart", "", 200))
	if restarted.PID == started.PID || restarted.Status != "running" {
		t.Fatalf("restart=%+v", restarted)
	}
	if err := syscall.Kill(started.PID, 0); err != syscall.ESRCH {
		t.Fatalf("old PID retained: %v", err)
	}
	stopped := readService(t, requestRuntime(t, handler, "POST", "/background-services/"+created.ID+"/stop", "", 200))
	if stopped.Status != "stopped" || stopped.PID != 0 {
		t.Fatalf("stopped=%+v", stopped)
	}
	if err := syscall.Kill(restarted.PID, 0); err != syscall.ESRCH {
		t.Fatalf("stopped PID retained: %v", err)
	}
	requestRuntime(t, handler, "DELETE", "/background-services", `{"id":"`+created.ID+`"}`, 200)
	requestRuntime(t, handler, "GET", "/background-services/"+created.ID, "", 404)
}
func TestStudioRESTRejectsUnsafeProcessRequestsAndRuntimeFields(t *testing.T) {
	handler := newServer(t, nil).Handler()
	for _, body := range []string{`{"name":"test","command":"sh","pid":123}`, `{"name":"test","command":"sh"} {}`, `null`, `{"name":"test"}`, `{"name":"test","command":"sh","port_hint":70000}`} {
		requestRuntime(t, handler, "POST", "/background-services", body, 400)
	}
	requestRuntime(t, handler, "POST", "/background-services/discovered/0/terminate", `{"identity":"test","confirmed":true}`, 400)
	requestRuntime(t, handler, "POST", "/background-services/discovered/1/terminate", `{"identity":"test","confirmed":false}`, 403)
	requestRuntime(t, handler, "POST", "/background-services/discovered/1/terminate", `{"identity":"stale","confirmed":true}`, 409)
	requestRuntime(t, handler, "POST", "/background-services/no-service/unknown", "", 404)
}
func TestStudioSSECarriesCommittedServiceChanges(t *testing.T) {
	s := newServer(t, nil)
	httpServer := httptest.NewServer(s.Handler())
	defer httpServer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "GET", httpServer.URL+"/api/studio/v1/events", nil)
	request.Host = "127.0.0.1:19199"
	request.Header.Set("Authorization", "Bearer secret")
	response, err := httpServer.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	if line, err := reader.ReadString('\n'); err != nil || !strings.Contains(line, "heartbeat") {
		t.Fatalf("heartbeat=%q err=%v", line, err)
	}
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	requestRuntime(t, s.Handler(), "POST", "/background-services", `{"name":"SSE service","command":"sh"}`, 201)
	var block strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		block.WriteString(line)
		if line == "\n" {
			break
		}
	}
	if !strings.Contains(block.String(), "event: background_service.updated") || !strings.Contains(block.String(), `"name":"SSE service"`) {
		t.Fatalf("event=%s", block.String())
	}
}

func TestSlowStudioViewerCannotStopRunningService(t *testing.T) {
	runtime := runtimeFixtureWithCapacity(t, 1)
	stream, unsubscribe := runtime.Events.Subscribe()
	defer unsubscribe()
	s, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	created := readService(t, requestRuntime(t, s.Handler(), "POST", "/background-services", `{"name":"slow-viewer daemon","command":"sh","args":["-c","sleep 60 & wait"]}`, 201))
	started := readService(t, requestRuntime(t, s.Handler(), "POST", "/background-services/"+created.ID+"/start", "", 200))
	if started.Status != "running" || started.PID < 1 {
		t.Fatalf("slow viewer changed process lifetime: %+v", started)
	}
	if err := syscall.Kill(started.PID, 0); err != nil {
		t.Fatalf("running process was stopped: %v", err)
	}
	<-stream
	if reset := <-stream; reset.Type != "stream_reset" {
		t.Fatalf("missing stream reset: %+v", reset)
	}
	if _, ok := <-stream; ok {
		t.Fatal("slow viewer not disconnected")
	}
}
