package restapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/contextbundle"
	"github.com/suxuan/suxuan/src/backend/domain/event"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/profile"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/filestore"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/platform/eventbus"
)

const testToken = "desktop-test-token"

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type testFixture struct {
	handler       http.Handler
	secureHandler http.Handler
	store         *sqlite.Store
	taskID        identity.TaskID
	localPerson   identity.PersonID
	agentID       identity.AgentID
	remote        identity.PersonID
	workspace     string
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

	var contextData struct {
		Payload struct {
			ContextItems []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"context_items"`
		} `json:"payload"`
	}
	decodeData(t, taskEnvelope, &contextData)
	if len(contextData.Payload.ContextItems) != 1 || contextData.Payload.ContextItems[0].Kind != "fact" || contextData.Payload.ContextItems[0].Text != "request context" {
		t.Fatalf("task context = %#v", contextData.Payload.ContextItems)
	}

	decisionBody := []byte(`{"status":"accepted"}`)
	decisionHeaders := map[string]string{"Content-Type": "application/json", "If-Match": `"2"`, "Idempotency-Key": "accept-once"}
	accepted := doAuthorized(t, fixture.handler, http.MethodPatch, "/api/v1/tasks/"+string(fixture.taskID), decisionBody, decisionHeaders)
	acceptedEnvelope := assertEnvelopeCode(t, accepted, http.StatusOK, 0)
	var acceptedData struct {
		Status      string `json:"status"`
		Revision    uint64 `json:"revision"`
		Permissions struct {
			CanExecute bool `json:"can_execute"`
		} `json:"permissions"`
	}
	decodeData(t, acceptedEnvelope, &acceptedData)
	if acceptedData.Status != "accepted" || acceptedData.Revision != 3 || !acceptedData.Permissions.CanExecute {
		t.Fatalf("accepted task = %#v", acceptedData)
	}

	replayed := doAuthorized(t, fixture.handler, http.MethodPatch, "/api/v1/tasks/"+string(fixture.taskID), decisionBody, decisionHeaders)
	assertEnvelopeCode(t, replayed, http.StatusOK, 0)
	if replayed.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("repeated mutation was not served from the idempotency record")
	}

	executeBody := []byte(`{"agent_id":"` + string(fixture.agentID) + `","local_project_path":"` + fixture.workspace + `"}`)
	executeHeaders := map[string]string{"Content-Type": "application/json", "If-Match": `"3"`, "Idempotency-Key": "execute-once"}
	executed := doAuthorized(t, fixture.handler, http.MethodPost, "/api/v1/tasks/"+string(fixture.taskID)+"/attempts", executeBody, executeHeaders)
	executedEnvelope := assertEnvelopeCode(t, executed, http.StatusOK, 0)
	var executedData struct {
		Status          string  `json:"status"`
		Revision        uint64  `json:"revision"`
		AssignedAgentID *string `json:"assigned_agent_id"`
		Permissions     struct {
			CanExecute bool `json:"can_execute"`
		} `json:"permissions"`
	}
	decodeData(t, executedEnvelope, &executedData)
	if executedData.Status != "starting" || executedData.Revision != 4 || executedData.AssignedAgentID == nil || *executedData.AssignedAgentID != string(fixture.agentID) || executedData.Permissions.CanExecute {
		t.Fatalf("executed task = %#v", executedData)
	}
	executedReplay := doAuthorized(t, fixture.handler, http.MethodPost, "/api/v1/tasks/"+string(fixture.taskID)+"/attempts", executeBody, executeHeaders)
	assertEnvelopeCode(t, executedReplay, http.StatusOK, 0)
	if executedReplay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("repeated execution was not served from the idempotency record")
	}
	duplicateExecution := doAuthorized(t, fixture.handler, http.MethodPost, "/api/v1/tasks/"+string(fixture.taskID)+"/attempts", executeBody, map[string]string{"Content-Type": "application/json", "If-Match": `"4"`, "Idempotency-Key": "execute-again"})
	assertEnvelopeCode(t, duplicateExecution, http.StatusConflict, 20001)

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

	resultContent := []byte("downloadable result")
	resultPath := filepath.Join(fixture.workspace, "result.txt")
	if err := os.WriteFile(resultPath, resultContent, 0o600); err != nil {
		t.Fatalf("write result artifact: %v", err)
	}
	digest := sha256.Sum256(resultContent)
	resultArtifactID := identity.NewArtifactID()
	if err := fixture.store.Repositories().Artifacts.Insert(context.Background(), &artifact.Artifact{
		ID: resultArtifactID, OwnerPersonID: fixture.localPerson, TaskID: &fixture.taskID,
		Name: "result.txt", MIMEType: "text/plain", SizeBytes: int64(len(resultContent)),
		SHA256: hex.EncodeToString(digest[:]), Path: resultPath, Status: artifact.StatusReady,
		CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("insert result artifact: %v", err)
	}
	resultBundleID := identity.NewBundleID()
	if err := fixture.store.WithinTx(context.Background(), func(repos application.Repositories) error {
		current, err := repos.Tasks.Get(context.Background(), fixture.taskID)
		if err != nil {
			return err
		}
		current.ResultBundleID = &resultBundleID
		if err := repos.Tasks.Update(context.Background(), current); err != nil {
			return err
		}
		return repos.Results.Insert(context.Background(), result.Bundle{
			ID: resultBundleID, AttemptID: identity.NewAttemptID(), Summary: "download result",
			Items:     []result.Item{{ID: "download-item", Ordinal: 1, Kind: result.KindArtifact, Title: "result.txt", ArtifactID: &resultArtifactID}},
			CreatedAt: time.Now().UTC(),
		})
	}); err != nil {
		t.Fatalf("insert result bundle: %v", err)
	}
	artifactResponse := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/artifacts/"+string(resultArtifactID), nil, map[string]string{"Accept": "application/octet-stream"})
	if artifactResponse.Code != http.StatusOK || artifactResponse.Header().Get("Content-Type") != "text/plain" || !bytes.Equal(artifactResponse.Body.Bytes(), resultContent) {
		t.Fatalf("artifact response status=%d type=%q body=%q", artifactResponse.Code, artifactResponse.Header().Get("Content-Type"), artifactResponse.Body.Bytes())
	}
	if artifactResponse.Header().Get("Content-Disposition") == "" || artifactResponse.Header().Get("ETag") == "" {
		t.Fatal("artifact response did not include download metadata")
	}
	notModified := doAuthorized(t, fixture.handler, http.MethodGet, "/api/v1/artifacts/"+string(resultArtifactID), nil, map[string]string{"If-None-Match": artifactResponse.Header().Get("ETag")})
	if notModified.Code != http.StatusNotModified {
		t.Fatalf("artifact conditional response = %d, want %d", notModified.Code, http.StatusNotModified)
	}

	wrongMethod := doAuthorized(t, fixture.handler, http.MethodPost, "/api/v1/local-node", nil, nil)
	assertEnvelopeCode(t, wrongMethod, http.StatusMethodNotAllowed, 10006)
}

func TestDesktopRESTServesStaticApplicationBeforeAPIAuthentication(t *testing.T) {
	staticDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("<!doctype html><title>Suxuan</title>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "assets.js"), []byte("console.log('Suxuan')"), 0o644); err != nil {
		t.Fatalf("write asset: %v", err)
	}

	server := restapi.New(restapi.Config{Token: testToken, StaticDir: staticDir, AppVersion: "test", ProtocolVersion: "1"}, nil, nil, nil)

	index := doRequest(t, server.Handler(), http.MethodGet, "/", nil, nil)
	if index.Code != http.StatusOK || index.Body.String() != "<!doctype html><title>Suxuan</title>" {
		t.Fatalf("static index response = status %d body %q", index.Code, index.Body.String())
	}
	asset := doRequest(t, server.Handler(), http.MethodGet, "/assets.js", nil, nil)
	if asset.Code != http.StatusOK || asset.Body.String() != "console.log('Suxuan')" {
		t.Fatalf("static asset response = status %d body %q", asset.Code, asset.Body.String())
	}

	api := doRequest(t, server.Handler(), http.MethodGet, "/api/v1/local-node", nil, nil)
	assertEnvelopeCode(t, api, http.StatusUnauthorized, 10003)
	for _, path := range []string{"/api", "/api/v1/does-not-exist"} {
		unknownAPI := doAuthorized(t, server.Handler(), http.MethodGet, path, nil, nil)
		assertEnvelopeCode(t, unknownAPI, http.StatusNotFound, 10005)
	}
}

func TestDesktopRESTSerializesConcurrentIdempotentMutations(t *testing.T) {
	fixture := newFixture(t)
	body := []byte(`{"status":"accepted"}`)
	request := func() *httptest.ResponseRecorder {
		return doAuthorized(t, fixture.handler, http.MethodPatch, "/api/v1/tasks/"+string(fixture.taskID), body, map[string]string{
			"Content-Type": "application/json", "If-Match": `"2"`, "Idempotency-Key": "concurrent-accept-once",
		})
	}
	responses := make(chan *httptest.ResponseRecorder, 2)
	go func() { responses <- request() }()
	go func() { responses <- request() }()

	first, second := <-responses, <-responses
	assertEnvelopeCode(t, first, http.StatusOK, 0)
	assertEnvelopeCode(t, second, http.StatusOK, 0)
	if first.Header().Get("Idempotency-Replayed") == second.Header().Get("Idempotency-Replayed") {
		t.Fatalf("concurrent responses replay headers = %q and %q, want exactly one replay", first.Header().Get("Idempotency-Replayed"), second.Header().Get("Idempotency-Replayed"))
	}
	if first.Body.String() != second.Body.String() {
		t.Fatalf("concurrent responses differ:\nfirst=%s\nsecond=%s", first.Body.String(), second.Body.String())
	}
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

	legacyAcceptance := doAuthorized(t, fixture.handler, http.MethodPatch, path, []byte(`{"status":"accepted","assigned_agent_id":"legacy-agent","local_working_directory":"/tmp"}`), map[string]string{"Content-Type": "application/json", "If-Match": `"2"`, "Idempotency-Key": "legacy-acceptance"})
	assertEnvelopeCode(t, legacyAcceptance, http.StatusBadRequest, 10002)

	missingExecuteKey := doAuthorized(t, fixture.handler, http.MethodPost, path+"/attempts", []byte(`{"agent_id":"agent","local_project_path":"/tmp"}`), map[string]string{"Content-Type": "application/json", "If-Match": `"2"`})
	assertEnvelopeCode(t, missingExecuteKey, http.StatusBadRequest, 10001)

	cancelPath := path + "/cancel"
	missingCancelKey := doAuthorized(t, fixture.handler, http.MethodPost, cancelPath, nil, nil)
	assertEnvelopeCode(t, missingCancelKey, http.StatusBadRequest, 10001)
	foreignCancel := doAuthorized(t, fixture.handler, http.MethodPost, cancelPath, nil, map[string]string{"Idempotency-Key": "foreign-cancel"})
	assertEnvelopeCode(t, foreignCancel, http.StatusForbidden, 10004)

	processingBody := []byte(`{"status":"accepted"}`)
	digest := sha256.Sum256(processingBody)
	if _, _, err := fixture.store.BeginIdempotency(context.Background(), application.IdempotencyRecord{
		Key: "processing-accept", Method: http.MethodPatch, Path: path, RequestHash: hex.EncodeToString(digest[:]), CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("begin processing idempotency key: %v", err)
	}
	processing := doAuthorized(t, fixture.handler, http.MethodPatch, path, processingBody, map[string]string{"Content-Type": "application/json", "If-Match": `"2"`, "Idempotency-Key": "processing-accept"})
	assertEnvelopeCode(t, processing, http.StatusServiceUnavailable, 10012)
}

func newFixture(t *testing.T) testFixture {
	t.Helper()
	return newFixtureWithOrigin(t, "http://127.0.0.1:9090")
}

func newFixtureWithOrigin(t *testing.T, allowedOrigin string) testFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlite.Open(filepath.Join(root, "hub.db"))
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
		OS: "darwin", Arch: "arm64", SuxuanName: "Local Suxuan", ListenAddress: "127.0.0.1", Port: 9090,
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
		Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true, Cancel: true},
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
	if err := store.UpsertHub(ctx, profile.Hub{ID: remoteHub, DeviceID: remoteDevice, Name: "Remote Suxuan", Address: "10.0.0.2", Port: 9090, AppVersion: "test", ProtocolVersion: "1", Status: "online", NetworkStatus: "connected", LatencyMS: 12, LastSeenAt: &now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert remote hub: %v", err)
	}
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: remoteAgent, DeviceID: remoteDevice, Provider: agent.ProviderCodex, DisplayName: "Remote Codex", Command: "codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, LastHeartbeatAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("upsert remote agent: %v", err)
	}

	bus := eventbus.New()
	clock := fixedClock{now: now}
	files := filestore.New()
	tasks, err := application.NewTaskService(store, store, clock, bus, application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), files)
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	contextValue := contextbundle.NewBundle("review context", []contextbundle.Item{{ID: "fact-1", Ordinal: 1, Kind: contextbundle.KindFact, Title: "Request context", Text: "request context"}}, now)
	created := task.New(task.NewParams{ID: identity.NewTaskID(), TraceID: identity.NewTraceID(), OriginPersonID: remotePerson, OriginDeviceID: remoteDevice, TargetPersonID: localPerson, TargetDeviceID: localDevice, Title: "Review the API", Description: "Review the implementation", ExpectedOutput: "A concise report", Execution: task.ExecutionSpec{TimeoutSeconds: 60}, ContextID: contextValue.ID, Now: now})
	if err := store.WithinTx(ctx, func(repositories application.Repositories) error {
		if err := repositories.Contexts.Insert(ctx, contextValue); err != nil {
			return err
		}
		if err := repositories.Tasks.Insert(ctx, created); err != nil {
			return err
		}
		return repositories.Events.Insert(ctx, event.New(created.ID, created.TraceID, created.Revision, "task.created", "origin", string(remotePerson), nil, now))
	}); err != nil {
		t.Fatalf("insert task fixture: %v", err)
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

	desktop, err := application.NewDesktopService(store, tasks, nil, testDispatcher{}, testConnectionManager{}, files, files, clock, bus)
	if err != nil {
		t.Fatalf("NewDesktopService: %v", err)
	}
	server := restapi.New(restapi.Config{Token: testToken, AppVersion: "test", ProtocolVersion: "1"}, desktop, store, bus)
	secureServer := restapi.New(restapi.Config{Address: "127.0.0.1:9090", Token: testToken, AllowedOrigin: allowedOrigin, AppVersion: "test", ProtocolVersion: "1"}, desktop, store, bus)
	return testFixture{handler: server.Handler(), secureHandler: secureServer.Handler(), store: store, taskID: created.ID, localPerson: localPerson, agentID: localAgent, remote: remotePerson, workspace: t.TempDir()}
}

func TestDesktopRESTRejectsForeignHostAndOrigin(t *testing.T) {
	fixture := newFixture(t)

	wrongHost := doAuthorizedWithRequest(t, fixture.secureHandler, func(request *http.Request) {
		request.Host = "127.0.0.1:9091"
	}, http.MethodGet, "/api/v1/local-node", nil, nil)
	assertEnvelopeCode(t, wrongHost, http.StatusForbidden, 10004)

	wrongOrigin := doAuthorizedWithRequest(t, fixture.secureHandler, func(request *http.Request) {
		request.Host = "127.0.0.1:9090"
		request.Header.Set("Origin", "http://localhost:5173")
	}, http.MethodGet, "/api/v1/local-node", nil, nil)
	assertEnvelopeCode(t, wrongOrigin, http.StatusForbidden, 10004)

	allowed := doAuthorizedWithRequest(t, fixture.secureHandler, func(request *http.Request) {
		request.Host = "127.0.0.1:9090"
		request.Header.Set("Origin", "http://127.0.0.1:9090")
	}, http.MethodGet, "/api/v1/local-node", nil, nil)
	assertEnvelopeCode(t, allowed, http.StatusOK, 0)
}

type testConnectionManager struct{}

type testDispatcher struct{}

func (testDispatcher) Enqueue(context.Context, application.DispatchRequest) error { return nil }

func (testConnectionManager) Connection(context.Context) (application.ConnectionView, error) {
	return application.ConnectionView{Enabled: false, Peers: []application.ConnectionPeerView{}}, nil
}

func (testConnectionManager) UpdateKey(context.Context, string) (application.ConnectionView, error) {
	return application.ConnectionView{}, nil
}

func (testConnectionManager) ClearKey(context.Context) (application.ConnectionView, error) {
	return application.ConnectionView{}, nil
}

func doAuthorized(t *testing.T, handler http.Handler, method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	if headers == nil {
		headers = make(map[string]string)
	}
	headers["Authorization"] = "Bearer " + testToken
	return doRequest(t, handler, method, path, body, headers)
}

func doAuthorizedWithRequest(t *testing.T, handler http.Handler, configure func(*http.Request), method, path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	if headers == nil {
		headers = make(map[string]string)
	}
	headers["Authorization"] = "Bearer " + testToken
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Accept", "application/json")
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	configure(request)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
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

func TestDesktopRESTIndependentUICORS(t *testing.T) {
	const origin = "http://127.0.0.1:34567"
	fixture := newFixtureWithOrigin(t, origin)
	for _, method := range []string{http.MethodGet, http.MethodOptions} {
		t.Run(method, func(t *testing.T) {
			r := httptest.NewRequest(method, "/api/v1/local-node", nil)
			r.Host = "127.0.0.1:9090"
			r.Header.Set("Origin", origin)
			if method == http.MethodGet {
				r.Header.Set("Authorization", "Bearer "+testToken)
			}
			r.Header.Set("Access-Control-Request-Method", "GET")
			r.Header.Set("Access-Control-Request-Headers", "Authorization, Last-Event-ID")
			w := httptest.NewRecorder()
			fixture.secureHandler.ServeHTTP(w, r)
			want := http.StatusOK
			if method == http.MethodOptions {
				want = http.StatusNoContent
			}
			if w.Code != want || w.Header().Get("Access-Control-Allow-Origin") != origin {
				t.Fatalf("status=%d CORS=%q", w.Code, w.Header().Get("Access-Control-Allow-Origin"))
			}
		})
	}
	r := httptest.NewRequest(http.MethodOptions, "/api/v1/local-node", nil)
	r.Host = "attacker.example"
	r.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	fixture.secureHandler.ServeHTTP(w, r)
	assertEnvelopeCode(t, w, http.StatusForbidden, 10004)
}
