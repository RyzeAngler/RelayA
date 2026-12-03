package restapi_test

import (
	"encoding/json"
	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func requestRuntime(t *testing.T, handler http.Handler, method, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	response := runtimeResponse(handler, method, path, body)
	if response.Code != status {
		t.Fatalf("%s %s = %d body=%s", method, path, response.Code, response.Body.String())
	}
	return response
}

func runtimeResponse(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "http://127.0.0.1:19199/api/studio/v1"+path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func dataOf[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var envelope struct {
		Code int `json:"code"`
		Data T   `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Code != 0 {
		t.Fatalf("error envelope: %s", response.Body.String())
	}
	return envelope.Data
}
func jsonBody(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}
func httpProject(t *testing.T, handler http.Handler) (chatroom.Project, string) {
	t.Helper()
	root := t.TempDir()
	command := exec.Command("git", "-C", root, "init", "--quiet")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, output)
	}
	file := filepath.Join(root, "README.md")
	if err := os.WriteFile(file, []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "--", "README.md"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "base"}} {
		output, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("Git: %v %s", err, output)
		}
	}
	project := dataOf[chatroom.Project](t, requestRuntime(t, handler, "POST", "/projects", jsonBody(t, map[string]any{"name": "HTTP project", "root_path": root}), 201))
	return project, root
}
func httpRoom(t *testing.T, handler http.Handler, projectID string) chatroom.Room {
	t.Helper()
	return dataOf[chatroom.Room](t, requestRuntime(t, handler, "POST", "/projects/"+projectID+"/rooms", `{"title":"HTTP room"}`, 201))
}

func directDraftBody(t *testing.T, room chatroom.Room, agent chatroom.RoomAgent, task string) string {
	t.Helper()
	return jsonBody(t, application.DraftPlanRequest{RoomID: room.ID, SessionID: room.ActiveSessionID, ClientSubmissionID: uuid.NewString(), EncodedText: "@{" + agent.ID + ":" + agent.DisplayName + "} " + task})
}
