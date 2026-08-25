package restapi_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/infrastructure/inbound/restapi"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

const testToken = "desktop-test-token"

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type testFixture struct {
	handler http.Handler
	taskID  identity.TaskID
	agentID identity.AgentID
	remote  identity.PersonID
}

type apiEnvelope struct {
	Code      int             `json:"code"`
	Message   string          `json:"message"`
	Data      json.RawMessage `json:"data"`
	RequestID string          `json:"request_id"`
}

func TestDesktopRESTResourcesAndMutations(t *testing.T) {
	fixture := newFixture(t)

	health := doRequest(t, fixture.handler, http.MethodGet, "/api/v1/health", nil, nil)
	assertEnvelopeCode(t, health, http.StatusOK, 0)

	unauthorized := doRequest(t, fixture.handler, http.MethodGet, "/api/v1/local-node", nil, nil)
	assertEnvelopeCode(t, unauthorized, http.StatusUnauthorized, 10003)

	team := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/team/members?query=Remote&page=1&page_size=20", nil, nil)
	teamEnvelope := assertEnvelopeCode(t, team, http.StatusOK, 0)
	var teamData struct {
		Items []struct {
			PersonID        string `json:"person_id"`
			CanReceiveTasks bool   `json:"can_receive_tasks"`
		} `json:"items"`
	}
	decodeData(t, teamEnvelope, &teamData)
	if len(teamData.Items) != 1 || teamData.Items[0].PersonID != string(fixture.remote) || !teamData.Items[0].CanReceiveTasks {
		t.Fatalf("team response = %#v", teamData)
	}

	detail := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/team/members/"+string(fixture.remote), nil, nil)
	assertEnvelopeCode(t, detail, http.StatusOK, 0)

	taskResponse := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/tasks/"+string(fixture.taskID)+"?include=eligible_agents", nil, nil)
	taskEnvelope := assertEnvelopeCode(t, taskResponse, http.StatusOK, 0)
	if got := taskResponse.Header().Get("ETag"); got != `"2"` {
		t.Fatalf("task ETag = %q, want %q", got, `"2"`)
	}
	var taskData struct {
		Status         string `json:"status"`
		Revision       uint64 `json:"revision"`
		EligibleAgents []struct {
			AgentID    string `json:"agent_id"`
			Selectable bool   `json:"selectable"`
		} `json:"eligible_agents"`
	}
	decodeData(t, taskEnvelope, &taskData)
	if taskData.Status != "pending_acceptance" || taskData.Revision != 2 || len(taskData.EligibleAgents) != 1 || !taskData.EligibleAgents[0].Selectable {
		t.Fatalf("task detail = %#v", taskData)
	}

	decisionBody := []byte(`{"status":"accepted","assigned_agent_id":"` + string(fixture.agentID) + `"}`)
	decisionHeaders := map[string]string{"Content-Type": "application/json", "If-Match": `"2"`, "Idempotency-Key": "accept-once"}
	accepted := doAuthorized(t, fixture.handler, http.MethodPatch, "/api/v1/tasks/"+string(fixture.taskID), decisionBody, decisionHeaders)
	acceptedEnvelope := assertEnvelopeCode(t, accepted, http.StatusOK, 0)
	var acceptedData struct {
		Status   string `json:"status"`
		Revision uint64 `json:"revision"`
	}
	decodeData(t, acceptedEnvelope, &acceptedData)
	if acceptedData.Status != "accepted" || acceptedData.Revision != 3 {
		t.Fatalf("accepted task = %#v", acceptedData)
	}

	replayed := doAuthorized(t, fixture.handler, http.MethodPatch, "/api/v1/tasks/"+string(fixture.taskID), decisionBody, decisionHeaders)
	assertEnvelopeCode(t, replayed, http.StatusOK, 0)
	if replayed.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("repeated mutation was not served from the idempotency record")
	}

	settings := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/settings", nil, nil)
	settingsEnvelope := assertEnvelopeCode(t, settings, http.StatusOK, 0)
	var settingsData struct {
		Revision uint64 `json:"revision"`
	}
	decodeData(t, settingsEnvelope, &settingsData)
	settingsBody := []byte(`{"profile":{"display_name":"Updated User"}}`)
	settingsHeaders := map[string]string{"Content-Type": "application/json", "If-Match": `"` + uintString(settingsData.Revision) + `"`, "Idempotency-Key": "settings-once"}
	updatedSettings := doAuthorized(t, fixture.handler, http.MethodPatch, "/api/v1/settings", settingsBody, settingsHeaders)
	assertEnvelopeCode(t, updatedSettings, http.StatusOK, 0)

	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}
	avatarHeaders := map[string]string{"Content-Type": "image/png", "Idempotency-Key": "avatar-once"}
	avatar := doAuthorized(t, fixture.handler, http.MethodPut, "/api/v1/profile/avatar", png, avatarHeaders)
	avatarEnvelope := assertEnvelopeCode(t, avatar, http.StatusOK, 0)
	var avatarData struct {
		MediaID string `json:"media_id"`
	}
	decodeData(t, avatarEnvelope, &avatarData)
	media := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/media/"+avatarData.MediaID, nil, nil)
	if media.Code != http.StatusOK || media.Header().Get("Content-Type") != "image/png" || !bytes.Equal(media.Body.Bytes(), png) {
		t.Fatalf("media response status=%d type=%q body=%d bytes", media.Code, media.Header().Get("Content-Type"), media.Body.Len())
	}

	wrongMethod := doAuthorized(t, fixture.handler, http.MethodPost, "/api/v1/local-node", nil, nil)
	assertEnvelopeCode(t, wrongMethod, http.StatusMethodNotAllowed, 10006)
}

func TestDesktopRESTValidatesWriteContracts(t *testing.T) {
	fixture := newFixture(t)
	path := "/api/v1/tasks/" + string(fixture.taskID)

	missingKey := doAuthorized(t, fixture.handler, http.MethodPatch, path, []byte(`{"status":"rejected"}`), map[string]string{"Content-Type": "application/json", "If-Match": `"2"`})
	assertEnvelopeCode(t, missingKey, http.StatusBadRequest, 10001)

	invalidJSON := doAuthorized(t, fixture.handler, http.MethodPatch, path, []byte(`{"status":`), map[string]string{"Content-Type": "application/json", "If-Match": `"2"`, "Idempotency-Key": "invalid-json"})
	assertEnvelopeCode(t, invalidJSON, http.StatusBadRequest, 10002)

	wrongRevision := doAuthorized(t, fixture.handler, http.MethodPatch, path, []byte(`{"status":"rejected"}`), map[string]string{"Content-Type": "application/json", "If-Match": `"999"`, "Idempotency-Key": "wrong-revision"})
	assertEnvelopeCode(t, wrongRevision, http.StatusPreconditionFailed, 10008)
}

func newFixture(t *testing.T) testFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlite.Open(filepath.Join(root, "relaya.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	now := time.Date(2026, time.August, 24, 10, 30, 0, 0, time.UTC)
	dataDir := filepath.Join(root, "data")
	fileDir := filepath.Join(root, "files")
	for _, directory := range []string{dataDir, fileDir} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatalf("create directory: %v", err)
		}
	}
	if err := store.EnsureLocalNode(ctx, sqlite.BootstrapConfig{
		DisplayName: "Local User", Timezone: "Asia/Shanghai", DeviceName: "Local Mac", Hostname: "local",
		OS: "darwin", Arch: "arm64", RelayAName: "Local RelayA", ListenAddress: "127.0.0.1", Port: 9090,
		AppVersion: "test", ProtocolVersion: "1", DataDirectory: dataDir, FileDirectory: fileDir,
	}, now); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	localPerson, localDevice, _, err := store.GetLocalProfile(ctx)
	if err != nil {
		t.Fatalf("get local profile: %v", err)
	}

	localAgent := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{
		ID: localAgent, DeviceID: localDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex",
		Version: "test", Status: "online", Capabilities: agent.Capabilities{Start: true, Cancel: true},
		LastHeartbeatAt: &now, IsDefault: true, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("upsert local agent: %v", err)
	}

	remotePerson, remoteDevice, remoteHub, remoteAgent := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID(), identity.NewAgentID()
	if err := store.UpsertPerson(ctx, profile.Person{ID: remotePerson, DisplayName: "Remote Teammate", Timezone: "UTC", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert remote person: %v", err)
	}
	if err := store.UpsertDevice(ctx, profile.Device{ID: remoteDevice, PersonID: remotePerson, Name: "Remote Mac", Hostname: "remote", OS: "darwin", Arch: "arm64", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert remote device: %v", err)
	}
	if err := store.UpsertHub(ctx, profile.Hub{ID: remoteHub, DeviceID: remoteDevice, Name: "Remote RelayA", Address: "10.0.0.2", Port: 9090, AppVersion: "test", ProtocolVersion: "1", Status: "online", NetworkStatus: "connected", LatencyMS: 12, LastSeenAt: &now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert remote hub: %v", err)
	}
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: remoteAgent, DeviceID: remoteDevice, Provider: agent.ProviderCodex, DisplayName: "Remote Codex", Command: "codex", Version: "test", Status: "online", Capabilities: agent.Capabilities{Start: true}, LastHeartbeatAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert remote agent: %v", err)
	}

	bus := eventbus.New()
	clock := fixedClock{now: now}
	tasks := application.NewTaskService(store, store, clock, bus)
	created, err := tasks.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: remotePerson, OriginDeviceID: remoteDevice, TargetPersonID: localPerson,
		Title: "Review the API", Description: "Review the implementation", ExpectedOutput: "A concise report",
		Execution: task.ExecutionSpec{TimeoutSeconds: 60}, Context: contextbundle.NewBundle("review context", nil, now),
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := store.WithinTx(ctx, func(repositories application.Repositories) error {
		value, getErr := repositories.Tasks.Get(ctx, created.ID)
		if getErr != nil {
			return getErr
		}
		if transitionErr := value.Transition(task.StatusPendingAcceptance, now); transitionErr != nil {
			return transitionErr
		}
		value.ReceivedAt = &now
		return repositories.Tasks.Update(ctx, value)
	}); err != nil {
		t.Fatalf("prepare inbox task: %v", err)
	}

	desktop := application.NewDesktopService(store, tasks, nil, nil, clock, bus)
	server := restapi.New(restapi.Config{Token: testToken, AppVersion: "test", ProtocolVersion: "1"}, desktop, store, bus)
	return testFixture{handler: server.Handler(), taskID: created.ID, agentID: localAgent, remote: remotePerson}
}

func doAuthorized(t *testing.T, handler http.Handler, method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	if headers == nil {
		headers = make(map[string]string)
	}
	headers["Authorization"] = "Bearer " + testToken
	return doRequest(t, handler, method, path, body, headers)
}

func doRequest(t *testing.T, handler http.Handler, method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Accept", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func assertEnvelopeCode(t *testing.T, response *httptest.ResponseRecorder, wantStatus, wantCode int) apiEnvelope {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("HTTP status = %d, want %d; body=%s", response.Code, wantStatus, response.Body.String())
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode envelope: %v; body=%s", err, response.Body.String())
	}
	if envelope.Code != wantCode || envelope.RequestID == "" {
		t.Fatalf("envelope = %#v, want code %d", envelope, wantCode)
	}
	return envelope
}

func decodeData(t *testing.T, envelope apiEnvelope, target any) {
	t.Helper()
	if err := json.Unmarshal(envelope.Data, target); err != nil {
		t.Fatalf("decode data: %v; data=%s", err, envelope.Data)
	}
}

func uintString(value uint64) string {
	return strconv.FormatUint(value, 10)
}
