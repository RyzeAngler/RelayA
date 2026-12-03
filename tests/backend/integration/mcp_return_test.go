//go:build unix

package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/profile"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/domain/task"
	"github.com/suxuan/suxuan/src/backend/infrastructure/inbound/localrpc"
	"github.com/suxuan/suxuan/src/backend/infrastructure/inbound/mcprpc"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/codexreturn"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/filestore"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/sqlite"
	"github.com/suxuan/suxuan/src/backend/mcpserver"
	"github.com/suxuan/suxuan/src/backend/pkg/hubprotocol"
	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
)

type testReturnClock struct{ now time.Time }

func (c *testReturnClock) Now() time.Time { return c.now }

type testReturnAdapter struct {
	mu            sync.Mutex
	requests      []application.ReturnRequest
	lookups       int
	receipt       application.ReturnReceipt
	sendErr       error
	callback      func(application.ReturnRequest)
	lookupReceipt application.ReturnReceipt
}

func (a *testReturnAdapter) Check(context.Context, string) (application.ReturnCapability, error) {
	return application.ReturnCapability{Available: true, ProfileRef: "verified-test-host"}, nil
}
func (a *testReturnAdapter) Enqueue(_ context.Context, r application.ReturnRequest) (application.ReturnReceipt, error) {
	a.mu.Lock()
	a.requests = append(a.requests, r)
	a.mu.Unlock()
	if a.callback != nil {
		a.callback(r)
	}
	return a.receipt, a.sendErr
}
func (a *testReturnAdapter) Lookup(context.Context, application.ReturnRequest) (application.ReturnReceipt, error) {
	a.lookups++
	if a.lookupReceipt.State != "" {
		return a.lookupReceipt, nil
	}
	return application.ReturnReceipt{State: "delivery_unknown", Reason: "queue item absent"}, nil
}

type returnFixture struct {
	store        *sqlite.Store
	service      *application.MCPService
	tasks        *application.TaskService
	adapter      *testReturnAdapter
	clock        *testReturnClock
	root, dbPath string
	target       identity.PersonID
	session      *mcp.ClientSession
}

func newReturnFixture(t *testing.T) *returnFixture {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "suxuan-return-")
	mustReturn(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	f := &returnFixture{root: root, dbPath: filepath.Join(root, "hub.db"), clock: &testReturnClock{now: time.Now().UTC()}, adapter: &testReturnAdapter{receipt: application.ReturnReceipt{State: "queued", SubmissionID: "submission-1"}}}
	f.store, err = sqlite.Open(f.dbPath)
	mustReturn(t, err)
	t.Cleanup(func() { _ = f.store.Close() })
	ctx := context.Background()
	mustReturn(t, f.store.Migrate(ctx))
	mustReturn(t, f.store.EnsureLocalNode(ctx, sqlite.BootstrapConfig{DisplayName: "Sender", ProtocolVersion: hubprotocol.Version, DataDirectory: root, FileDirectory: filepath.Join(root, "files")}, f.clock.now))
	f.target = identity.NewPersonID()
	device := identity.NewDeviceID()
	hub := identity.NewHubID()
	mustReturn(t, f.store.UpsertPerson(ctx, profile.Person{ID: f.target, DisplayName: "Receiver", CreatedAt: f.clock.now, UpdatedAt: f.clock.now}))
	mustReturn(t, f.store.UpsertDevice(ctx, profile.Device{ID: device, PersonID: f.target, Name: "Receiver", CreatedAt: f.clock.now, UpdatedAt: f.clock.now}))
	mustReturn(t, f.store.UpsertHub(ctx, profile.Hub{ID: hub, DeviceID: device, ProtocolVersion: hubprotocol.Version, Status: "online", NetworkStatus: "connected", UpdatedAt: f.clock.now}))
	mustReturn(t, f.store.UpsertAgent(ctx, agent.Endpoint{ID: identity.NewAgentID(), DeviceID: device, Provider: agent.ProviderCodex, Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: f.clock.now, UpdatedAt: f.clock.now}))
	files := filestore.New()
	f.tasks, err = application.NewTaskService(f.store, f.store, f.clock, nil, application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), files)
	mustReturn(t, err)
	person, _, _, err := f.store.GetLocalProfile(ctx)
	mustReturn(t, err)
	artifacts, err := application.NewArtifactService(f.store, files, filepath.Join(root, "files"), person, f.clock)
	mustReturn(t, err)
	f.service, err = application.NewMCPService(f.store, f.tasks, artifacts, files, f.store.Repositories().Returns, f.clock)
	mustReturn(t, err)
	f.service.SetReturnAdapter(f.adapter)
	router := localrpc.NewRouter()
	mustReturn(t, mcprpc.Register(router, f.service))
	mustReturn(t, router.Register("system.health", func(context.Context, localapi.Request) (any, *localapi.Error) {
		return map[string]string{"protocol_version": localapi.Version}, nil
	}))
	ctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	endpoint := filepath.Join(root, "hub.sock")
	serverDone := make(chan error, 1)
	go func() { serverDone <- (&localrpc.Server{Endpoint: endpoint, Handler: router}).Serve(ctx) }()
	for attempts := 0; attempts < 100; attempts++ {
		if _, err := os.Stat(endpoint); err == nil {
			break
		}
		time.Sleep(time.Millisecond * 5)
	}
	server, err := mcpserver.New(mcpserver.LocalClient{Endpoint: endpoint}, "test")
	mustReturn(t, err)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	go func() { _ = server.Run(ctx, serverTransport) }()
	f.session, err = mcp.NewClient(&mcp.Implementation{Name: "isolated-test", Version: "test"}, nil).Connect(ctx, clientTransport, nil)
	mustReturn(t, err)
	t.Cleanup(func() { _ = f.session.Close(); cancel(); <-serverDone })
	return f
}
func mustReturn(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func returnCall[T any](t *testing.T, f *returnFixture, name, thread string, args any) T {
	t.Helper()
	meta := mcp.Meta{"itemId": "call-" + uuid.NewString()}
	if thread != "" {
		meta["threadId"] = thread
	}
	output, err := f.session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Meta: meta, Arguments: args})
	mustReturn(t, err)
	if output.IsError {
		t.Fatalf("%s: %#v", name, output.Content)
	}
	encoded, err := json.Marshal(output.StructuredContent)
	mustReturn(t, err)
	var result T
	mustReturn(t, json.Unmarshal(encoded, &result))
	return result
}
func (f *returnFixture) delegate(t *testing.T, thread, key string) application.MCPTaskCreated {
	return returnCall[application.MCPTaskCreated](t, f, "team_delegate", thread, application.MCPDelegateInput{IdempotencyKey: key, TargetPersonID: string(f.target), Title: "Review changes", Description: "Return a review"})
}
func (f *returnFixture) terminal(t *testing.T, id string) {
	mustReturn(t, f.tasks.Cancel(context.Background(), application.CancelTaskCommand{TaskID: identity.TaskID(id), ActorID: "sender"}))
}
func (f *returnFixture) notification(t *testing.T, id string) *application.ReturnNotification {
	value, err := f.store.Repositories().Returns.Status(context.Background(), identity.TaskID(id))
	mustReturn(t, err)
	if value == nil {
		t.Fatal("outbox missing")
	}
	return value
}

func TestMCPIPCBindingIsCallScopedAndCreationIdempotent(t *testing.T) {
	f := newReturnFixture(t)
	ctx := context.Background()
	first := f.delegate(t, "thread-a", "business-1")
	duplicate := f.delegate(t, "thread-a", "business-1")
	second := f.delegate(t, "thread-b", "business-1")
	missing := f.delegate(t, "", "business-1")
	if first.TaskID != duplicate.TaskID || first.TaskID == second.TaskID {
		t.Fatal("business creation idempotency is not scoped to the original thread")
	}
	for _, expected := range []struct{ id, thread string }{{first.TaskID, "thread-a"}, {second.TaskID, "thread-b"}, {missing.TaskID, ""}} {
		binding, found, err := f.store.Repositories().Returns.Binding(ctx, identity.TaskID(expected.id))
		mustReturn(t, err)
		if !found || binding.ThreadID != expected.thread || binding.CallID == "" {
			t.Fatalf("binding=%+v", binding)
		}
		current, err := f.tasks.Get(ctx, identity.TaskID(expected.id))
		mustReturn(t, err)
		if current.OriginSessionID != nil {
			t.Fatal("external thread polluted Suxuan OriginSessionID")
		}
		messages, err := f.store.Repositories().Wire.ListByAggregate(ctx, expected.id)
		mustReturn(t, err)
		for _, message := range messages {
			var payload map[string]any
			mustReturn(t, json.Unmarshal(message.Payload, &payload))
			if _, exists := payload["thread_id"]; exists || bytes.Contains(message.Payload, []byte("thread-a")) || bytes.Contains(message.Payload, []byte("thread-b")) || bytes.Contains(message.Payload, []byte("verified-test-host")) {
				t.Fatal("thread routed over LAN")
			}
		}
	}
	if missing.ReturnDelivery == nil || missing.ReturnDelivery.Mode != "query_only" {
		t.Fatalf("missing metadata mode=%+v", missing.ReturnDelivery)
	}
	conflicting, err := f.session.CallTool(ctx, &mcp.CallToolParams{Name: "team_delegate", Meta: mcp.Meta{"threadId": "thread-a"}, Arguments: application.MCPDelegateInput{IdempotencyKey: "business-1", TargetPersonID: string(f.target), Title: "Changed content", Description: "Other"}})
	mustReturn(t, err)
	if !conflicting.IsError {
		t.Fatal("same business key accepted changed payload")
	}
	page, err := f.service.Tasks(ctx, application.MCPTasksInput{Mailbox: "sent"})
	mustReturn(t, err)
	if len(page.Items) != 3 {
		t.Fatalf("tasks=%+v", page)
	}
}

func TestReturnQueuedRequiresOriginalThreadReadReceipt(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "queued")
	f.terminal(t, created.TaskID)
	first := f.notification(t, created.TaskID)
	if first.State != "pending" {
		t.Fatalf("initial outbox=%+v", first)
	}
	worker, err := application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	mustReturn(t, worker.Dispatch(context.Background()))
	if f.notification(t, created.TaskID).State != "queued" {
		t.Fatal("enqueue did not persist queued")
	}
	returnCall[application.TaskDetailView](t, f, "team_task", "thread-b", application.MCPTaskInput{TaskID: created.TaskID})
	if f.notification(t, created.TaskID).State != "queued" {
		t.Fatal("different thread acknowledged result")
	}
	detail := returnCall[application.MCPTaskWaitResult](t, f, "team_task_wait", "thread-a", application.MCPTaskWaitInput{TaskID: created.TaskID, TimeoutSeconds: 1})
	_ = detail
	if f.notification(t, created.TaskID).State != "queued" {
		t.Fatal("generating read response acknowledged undelivered output")
	}
	notification := f.notification(t, created.TaskID)
	returnCall[application.MCPResultAck](t, f, "team_result_ack", "thread-a", application.MCPResultAckInput{TaskID: created.TaskID, TerminalRevision: notification.Revision, NotificationID: notification.ID})
	if f.notification(t, created.TaskID).State != "retrieved" {
		t.Fatal("explicit original thread acknowledgement failed")
	}
	mustReturn(t, worker.Dispatch(context.Background()))
	if len(f.adapter.requests) != 1 {
		t.Fatal("duplicate notification")
	}
	if f.adapter.requests[0].ThreadID != "thread-a" || f.adapter.requests[0].ProfileRef != "verified-test-host" {
		t.Fatal("wrong original host")
	}
}

func TestReturnUnknownSurvivesRestartWithoutResending(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "unknown")
	f.terminal(t, created.TaskID)
	f.adapter.receipt = application.ReturnReceipt{State: "delivery_unknown"}
	f.adapter.sendErr = errors.New("lost response")
	worker, err := application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	mustReturn(t, worker.Dispatch(context.Background()))
	before := f.notification(t, created.TaskID)
	mustReturn(t, f.store.Close())
	f.store, err = sqlite.Open(f.dbPath)
	mustReturn(t, err)
	mustReturn(t, f.store.Migrate(context.Background()))
	f.clock.now = f.clock.now.Add(time.Minute)
	worker, err = application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	mustReturn(t, worker.Dispatch(context.Background()))
	after := f.notification(t, created.TaskID)
	if before.ID != after.ID || after.State != "delivery_unknown" || len(f.adapter.requests) != 1 || f.adapter.lookups != 1 {
		t.Fatalf("after=%+v requests=%d lookups=%d", after, len(f.adapter.requests), f.adapter.lookups)
	}
}

func TestReturnReceiptCannotOverwriteConcurrentRetrieval(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "race")
	f.terminal(t, created.TaskID)
	f.adapter.callback = func(request application.ReturnRequest) {
		value, err := f.store.Repositories().Returns.Status(context.Background(), identity.TaskID(request.TaskID))
		mustReturn(t, err)
		if value.State != "delivery_unknown" {
			t.Fatal("send occurred before uncertainty was durable")
		}
		mustReturn(t, f.store.Repositories().Returns.Acknowledge(context.Background(), value.TaskID, value.Revision, "codex", "thread-a", value.ID))
	}
	worker, err := application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	mustReturn(t, worker.Dispatch(context.Background()))
	if f.notification(t, created.TaskID).State != "retrieved" {
		t.Fatal("late enqueue receipt erased retrieval")
	}
}

func TestMCPResultFetchVerifiesVisibleArtifactAndCache(t *testing.T) {
	f := newReturnFixture(t)
	ctx := context.Background()
	created := f.delegate(t, "thread-a", "files")
	id := identity.TaskID(created.TaskID)
	fileID := identity.NewArtifactID()
	bundleID := identity.NewBundleID()
	contents := []byte("verified result bytes")
	digest := sha256.Sum256(contents)
	source := filepath.Join(f.root, "source.txt")
	mustReturn(t, os.WriteFile(source, contents, 0o600))
	mustReturn(t, f.store.WithinTx(ctx, func(repos application.Repositories) error {
		current, err := repos.Tasks.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := repos.Artifacts.Insert(ctx, &artifact.Artifact{ID: fileID, OwnerPersonID: f.target, TaskID: &id, Name: "report.txt", MIMEType: "text/plain", Path: source, SizeBytes: int64(len(contents)), SHA256: hex.EncodeToString(digest[:]), Status: artifact.StatusReceiving, CreatedAt: f.clock.now, UpdatedAt: f.clock.now}); err != nil {
			return err
		}
		if err := repos.Results.Insert(ctx, result.Bundle{ID: bundleID, AttemptID: identity.NewAttemptID(), Summary: "Completed", CreatedAt: f.clock.now, Items: []result.Item{{ID: uuid.NewString(), Ordinal: 1, Kind: result.KindArtifact, Title: "Report", ArtifactID: &fileID}}}); err != nil {
			return err
		}
		current.ResultBundleID = &bundleID
		current.Status = task.StatusCompleted
		current.Revision++
		current.UpdatedAt = f.clock.now
		if err := repos.Tasks.Update(ctx, current); err != nil {
			return err
		}
		return repos.Returns.EnqueueTerminal(ctx, current)
	}))
	worker, err := application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	mustReturn(t, worker.Dispatch(ctx))
	if len(f.adapter.requests) != 0 {
		t.Fatal("notification preceded file readiness")
	}
	stored, err := f.store.Repositories().Artifacts.Get(ctx, fileID)
	mustReturn(t, err)
	stored.Status = artifact.StatusReady
	mustReturn(t, f.store.Repositories().Artifacts.Update(ctx, stored))
	mustReturn(t, worker.Dispatch(ctx))
	if len(f.adapter.requests) != 1 {
		t.Fatal("ready result did not notify")
	}
	exported := returnCall[application.MCPResultFile](t, f, "team_result_fetch", "thread-a", application.MCPResultFetchInput{TaskID: created.TaskID, ArtifactID: string(fileID)})
	bytes, err := os.ReadFile(exported.Path)
	mustReturn(t, err)
	if string(bytes) != string(contents) || filepath.Dir(exported.Path) != filepath.Join(f.root, "files", "mcp-results") || exported.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("export=%+v", exported)
	}
	other := f.delegate(t, "thread-a", "other")
	if _, err := f.service.ResultFetch(ctx, application.MCPResultFetchInput{TaskID: other.TaskID, ArtifactID: string(fileID)}); !errors.Is(err, application.ErrNotFound) {
		t.Fatalf("unrelated task fetch err=%v", err)
	}
	mustReturn(t, os.WriteFile(source, []byte("corrupted"), 0o600))
	if _, err := f.service.ResultFetch(ctx, application.MCPResultFetchInput{TaskID: created.TaskID, ArtifactID: string(fileID)}); !errors.Is(err, application.ErrArtifactIntegrity) {
		t.Fatalf("corrupt result err=%v", err)
	}
}

func TestReturnSchemaAdditionPreservesExistingTasks(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "old-schema")
	mustReturn(t, f.store.Close())
	raw, err := sql.Open("sqlite", f.dbPath)
	mustReturn(t, err)
	for _, name := range []string{"return_outbox", "mcp_task_creations", "client_bindings"} {
		_, err := raw.Exec("DROP TABLE " + name)
		mustReturn(t, err)
	}
	mustReturn(t, raw.Close())
	f.store, err = sqlite.Open(f.dbPath)
	mustReturn(t, err)
	mustReturn(t, f.store.Migrate(context.Background()))
	current, err := f.store.Repositories().Tasks.Get(context.Background(), identity.TaskID(created.TaskID))
	mustReturn(t, err)
	if current.Title != "Review changes" {
		t.Fatal("existing task was lost")
	}
}

func TestMCPRPCRejectsIncompatibleBridge(t *testing.T) {
	f := newReturnFixture(t)
	router := localrpc.NewRouter()
	mustReturn(t, mcprpc.Register(router, f.service))
	request, err := localapi.NewRequest("1", "profile.get", struct{}{})
	mustReturn(t, err)
	request.ProtocolVersion = "1"
	_, apiErr := router.Handle(context.Background(), request)
	if apiErr == nil || apiErr.Code != "INCOMPATIBLE_LOCAL_API" {
		t.Fatalf("error=%+v", apiErr)
	}
}

func TestReturnPreSendFailureRetriesSafely(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "pre-send")
	f.terminal(t, created.TaskID)
	f.adapter.receipt = application.ReturnReceipt{State: "pending", Reason: "socket unavailable before send"}
	f.adapter.sendErr = errors.New("connect failed")
	worker, err := application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	mustReturn(t, worker.Dispatch(context.Background()))
	if f.notification(t, created.TaskID).State != "pending" {
		t.Fatal("known pre-send failure became uncertain")
	}
	f.clock.now = f.clock.now.Add(time.Minute)
	f.adapter.receipt = application.ReturnReceipt{State: "queued", SubmissionID: "retry-success"}
	f.adapter.sendErr = nil
	mustReturn(t, worker.Dispatch(context.Background()))
	if f.notification(t, created.TaskID).State != "queued" || len(f.adapter.requests) != 2 {
		t.Fatal("safe initial send did not retry")
	}
}

func TestReturnUnknownBlockedLookupNeverBecomesFreshSend(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "unknown-blocked")
	f.terminal(t, created.TaskID)
	f.adapter.receipt = application.ReturnReceipt{State: "delivery_unknown"}
	worker, err := application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	mustReturn(t, worker.Dispatch(context.Background()))
	f.adapter.lookupReceipt = application.ReturnReceipt{State: "blocked", Reason: "thread unavailable"}
	for i := 0; i < 2; i++ {
		f.clock.now = f.clock.now.Add(time.Minute)
		mustReturn(t, worker.Dispatch(context.Background()))
	}
	if f.notification(t, created.TaskID).State != "delivery_unknown" || len(f.adapter.requests) != 1 || f.adapter.lookups != 2 {
		t.Fatal("uncertain delivery escaped into fresh enqueue")
	}
}

func TestMCPConcurrentDelegateKeepsOneTaskAndBinding(t *testing.T) {
	f := newReturnFixture(t)
	ctx := localapi.WithCaller(context.Background(), localapi.Caller{ClientKind: "codex", ThreadID: "thread-a"})
	type result struct {
		value application.MCPTaskCreated
		err   error
	}
	results := make(chan result, 8)
	for i := 0; i < 8; i++ {
		go func() {
			value, err := f.service.Delegate(ctx, application.MCPDelegateInput{IdempotencyKey: "concurrent", TargetPersonID: string(f.target), Title: "Concurrent", Description: "Exactly one task"})
			results <- result{value, err}
		}()
	}
	id := ""
	for i := 0; i < 8; i++ {
		value := <-results
		mustReturn(t, value.err)
		if id == "" {
			id = value.value.TaskID
		}
		if value.value.TaskID != id {
			t.Fatal("concurrent business key created multiple tasks")
		}
	}
	messages, err := f.store.Repositories().Wire.ListByAggregate(ctx, id)
	mustReturn(t, err)
	if len(messages) != 1 {
		t.Fatalf("outbox messages=%d", len(messages))
	}
	binding, found, err := f.store.Repositories().Returns.Binding(ctx, identity.TaskID(id))
	mustReturn(t, err)
	if !found || binding.ThreadID != "thread-a" {
		t.Fatal("binding missing")
	}
}

func TestReturnOutboxAndTaskRollbackTogether(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "rollback")
	ctx := context.Background()
	sentinel := errors.New("event persistence failed")
	err := f.store.WithinTx(ctx, func(repos application.Repositories) error {
		current, err := repos.Tasks.Get(ctx, identity.TaskID(created.TaskID))
		if err != nil {
			return err
		}
		current.Status = task.StatusCancelled
		current.Revision++
		if err := repos.Tasks.Update(ctx, current); err != nil {
			return err
		}
		if err := repos.Returns.EnqueueTerminal(ctx, current); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	current, err := f.tasks.Get(ctx, identity.TaskID(created.TaskID))
	mustReturn(t, err)
	outbox, err := f.store.Repositories().Returns.Status(ctx, current.ID)
	mustReturn(t, err)
	if current.Status != task.StatusQueued || outbox != nil {
		t.Fatal("task/outbox transaction did not roll back")
	}
}

func TestReturnConcurrentDispatchEnqueuesOnce(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "dispatch-race")
	f.terminal(t, created.TaskID)
	entered := make(chan struct{})
	release := make(chan struct{})
	f.adapter.callback = func(application.ReturnRequest) { close(entered); <-release }
	worker, err := application.NewReturnDeliveryService(f.store, f.adapter, f.clock, nil)
	mustReturn(t, err)
	done := make(chan error, 1)
	go func() { done <- worker.Dispatch(context.Background()) }()
	<-entered
	mustReturn(t, worker.Dispatch(context.Background()))
	close(release)
	mustReturn(t, <-done)
	if len(f.adapter.requests) != 1 || f.notification(t, created.TaskID).State != "queued" {
		t.Fatal("concurrent workers sent more than one notification")
	}
}

func TestMCPStdioBridgeUsesRealIPC(t *testing.T) {
	f := newReturnFixture(t)
	binary := filepath.Join(f.root, "suxuan-mcp")
	command := exec.Command("go", "build", "-o", binary, "github.com/suxuan/suxuan/src/backend/cmd/suxuan-mcp")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build bridge: %v\n%s", err, output)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "isolated-stdio-test", Version: "test"}, nil).Connect(ctx, &mcp.CommandTransport{Command: exec.Command(binary, "--ipc", filepath.Join(f.root, "hub.sock"))}, nil)
	mustReturn(t, err)
	defer session.Close()
	output, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "team_delegate", Meta: mcp.Meta{"threadId": "stdio-thread", "itemId": "stdio-call"}, Arguments: application.MCPDelegateInput{IdempotencyKey: "stdio-create", TargetPersonID: string(f.target), Title: "Stdio task", Description: "Production bridge IPC"}})
	mustReturn(t, err)
	if output.IsError {
		t.Fatalf("stdio tool error: %+v", output.Content)
	}
	encoded, err := json.Marshal(output.StructuredContent)
	mustReturn(t, err)
	var created application.MCPTaskCreated
	mustReturn(t, json.Unmarshal(encoded, &created))
	binding, found, err := f.store.Repositories().Returns.Binding(ctx, identity.TaskID(created.TaskID))
	mustReturn(t, err)
	if !found || binding.ThreadID != "stdio-thread" || binding.CallID != "stdio-call" {
		t.Fatalf("stdio binding=%+v", binding)
	}
}

func TestInvalidOptionalCodexConfigKeepsMCPDelegationAvailable(t *testing.T) {
	f := newReturnFixture(t)
	path := filepath.Join(f.root, "invalid-codex-return.json")
	mustReturn(t, os.WriteFile(path, []byte("{}"), 0o600))
	var logs bytes.Buffer
	adapter := codexreturn.NewConfiguredReturnAdapter(path, slog.New(slog.NewTextHandler(&logs, nil)))
	capability, err := adapter.Check(context.Background(), "thread-a")
	mustReturn(t, err)
	if capability.Available || !strings.Contains(capability.Reason, "invalid_local_registration") || !strings.Contains(logs.String(), "automatic Codex result return unavailable") {
		t.Fatalf("capability=%+v logs=%s", capability, logs.String())
	}
	f.service.SetReturnAdapter(adapter)
	created := f.delegate(t, "thread-a", "invalid-config")
	if created.ReturnDelivery == nil || created.ReturnDelivery.Mode != "query_only" || !strings.Contains(created.ReturnDelivery.Reason, "invalid_local_registration") {
		t.Fatalf("creation=%+v", created)
	}
	detail := returnCall[application.TaskDetailView](t, f, "team_task", "thread-a", application.MCPTaskInput{TaskID: created.TaskID})
	if detail.TaskID != created.TaskID {
		t.Fatal("invalid optional configuration blocked task lookup")
	}
	f.terminal(t, created.TaskID)
	terminal := returnCall[application.TaskDetailView](t, f, "team_task", "thread-a", application.MCPTaskInput{TaskID: created.TaskID})
	if terminal.ReturnDelivery == nil || !terminal.ReturnDelivery.CanAcknowledge {
		t.Fatal("query-only original binding could not acknowledge retrieved result")
	}
	returnCall[application.MCPResultAck](t, f, "team_result_ack", "thread-a", application.MCPResultAckInput{TaskID: created.TaskID, TerminalRevision: terminal.ReturnDelivery.Revision, NotificationID: terminal.ReturnDelivery.ID})
}

func TestMCPResultAckRequiresOriginalThreadAndExactNotification(t *testing.T) {
	f := newReturnFixture(t)
	created := f.delegate(t, "thread-a", "explicit-ack")
	f.terminal(t, created.TaskID)
	detail := returnCall[application.TaskDetailView](t, f, "team_task", "thread-a", application.MCPTaskInput{TaskID: created.TaskID})
	if detail.ReturnDelivery == nil || detail.ReturnDelivery.State != "pending" || !detail.ReturnDelivery.CanAcknowledge {
		t.Fatal("read response incorrectly acknowledged delivery")
	}
	for _, thread := range []string{"thread-b", ""} {
		other := returnCall[application.TaskDetailView](t, f, "team_task", thread, application.MCPTaskInput{TaskID: created.TaskID})
		if other.ReturnDelivery == nil || other.ReturnDelivery.CanAcknowledge {
			t.Fatal("unbound caller was offered acknowledgement")
		}
	}
	notification := detail.ReturnDelivery
	input := application.MCPResultAckInput{TaskID: created.TaskID, TerminalRevision: notification.Revision, NotificationID: notification.ID}
	for _, test := range []struct {
		name, thread string
		revision     uint64
		notification string
	}{
		{"other thread", "thread-b", input.TerminalRevision, input.NotificationID},
		{"wrong revision", "thread-a", input.TerminalRevision + 1, input.NotificationID},
		{"wrong notification", "thread-a", input.TerminalRevision, uuid.NewString()},
		{"missing metadata", "", input.TerminalRevision, input.NotificationID},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := localapi.WithCaller(context.Background(), localapi.Caller{ClientKind: "codex", ThreadID: test.thread})
			_, err := f.service.ResultAck(ctx, application.MCPResultAckInput{TaskID: created.TaskID, TerminalRevision: test.revision, NotificationID: test.notification})
			if !errors.Is(err, application.ErrForbidden) {
				t.Fatalf("ack error=%v", err)
			}
			if f.notification(t, created.TaskID).State != "pending" {
				t.Fatal("invalid acknowledgement changed outbox")
			}
		})
	}
	for i := 0; i < 2; i++ {
		ack := returnCall[application.MCPResultAck](t, f, "team_result_ack", "thread-a", input)
		if ack.State != "retrieved" {
			t.Fatal("ack not idempotent")
		}
	}
	if f.notification(t, created.TaskID).State != "retrieved" {
		t.Fatal("matching acknowledgement not persisted")
	}
}
