package restapi_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/suxuan/suxuan/src/backend/application"
)

func TestAcceptAndExecuteValidatesBeforeChangingTask(t *testing.T) {
	fixture := newFixture(t)
	taskPath := "/api/v1/tasks/" + string(fixture.taskID)
	request := func(path, key string) (int, application.TaskDetailView) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"agent_id": string(fixture.agentID), "local_project_path": path})
		if err != nil {
			t.Fatal(err)
		}
		response := doAuthorized(t, fixture.handler, http.MethodPost, taskPath+"/accept-and-execute", body, map[string]string{
			"If-Match": `"2"`, "Idempotency-Key": key, "Content-Type": "application/json",
		})
		var value application.TaskDetailView
		if response.Code == http.StatusOK {
			decodeData(t, assertEnvelopeCode(t, response, http.StatusOK, 0), &value)
			if response.Header().Get("Idempotency-Replayed") != "true" && response.Header().Get("ETag") != `"4"` {
				t.Fatalf("ETag = %s", response.Header().Get("ETag"))
			}
		}
		return response.Code, value
	}
	if status, _ := request(filepath.Join(fixture.workspace, "missing"), "accept-invalid-directory"); status != http.StatusBadRequest {
		t.Fatalf("invalid directory status = %d", status)
	}
	response := doAuthorized(t, fixture.handler, http.MethodGet, taskPath, nil, nil)
	var current application.TaskDetailView
	decodeData(t, assertEnvelopeCode(t, response, http.StatusOK, 0), &current)
	if current.Revision != 2 || current.Status != "pending_acceptance" {
		t.Fatalf("invalid request mutated status %q, revision %d", current.Status, current.Revision)
	}
	for range 2 {
		status, value := request(fixture.workspace, "accept-and-start")
		if status != http.StatusOK || value.Status != "starting" || value.Revision != 4 || value.AcceptedAt == nil {
			t.Fatalf("accept and execute = HTTP %d, status %q, revision %d", status, value.Status, value.Revision)
		}
	}
}
