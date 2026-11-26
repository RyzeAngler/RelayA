package sqlite_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/artifact"
	"github.com/relaya/relaya/src/backend/domain/contextbundle"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/domain/profile"
	"github.com/relaya/relaya/src/backend/domain/result"
	"github.com/relaya/relaya/src/backend/domain/task"
	"github.com/relaya/relaya/src/backend/domain/wire"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/filestore"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/sqlite"
	"github.com/relaya/relaya/src/backend/platform/eventbus"
)

type fixedClock struct{ value time.Time }

func (c fixedClock) Now() time.Time { return c.value }

func TestTaskServicePersistsCreateAndAcceptAtomically(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	now := time.Date(2026, time.August, 24, 12, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: identity.NewAgentID(), DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}

	events := eventbus.New()
	stream, unsubscribe := events.Subscribe(4)
	t.Cleanup(unsubscribe)
	service, err := application.NewTaskService(store, store, fixedClock{value: now}, events, application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	created, err := service.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: originPerson,
		OriginDeviceID: originDevice,
		TargetPersonID: targetPerson,
		Title:          "Review task",
		Description:    "Review the changes",
		ExpectedOutput: "A report",
		Execution:      task.ExecutionSpec{Profile: "default", TimeoutSeconds: 60},
		Context: contextbundle.NewBundle("Relevant context", []contextbundle.Item{{
			ID: "item-1", Ordinal: 1, Kind: contextbundle.KindFact, Title: "Fact", Text: "value",
		}}, now),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Status != task.StatusQueued || created.TargetDeviceID != targetDevice {
		t.Fatalf("created task = %#v", created)
	}
	persisted, err := store.Repositories().Tasks.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get persisted task: %v", err)
	}
	if persisted.ContextBundleID != created.ContextBundleID {
		t.Fatalf("persisted context id = %s, want %s", persisted.ContextBundleID, created.ContextBundleID)
	}
	bundle, err := store.Repositories().Contexts.Get(ctx, created.ContextBundleID)
	if err != nil {
		t.Fatalf("get persisted context: %v", err)
	}
	if len(bundle.Items) != 1 || bundle.Items[0].Text != "value" {
		t.Fatalf("persisted context = %#v", bundle)
	}
	wires, err := store.Repositories().Wire.ListByAggregate(ctx, string(created.ID))
	if err != nil {
		t.Fatalf("list create wire messages: %v", err)
	}
	if len(wires) != 1 || wires[0].Status != wire.StatusPending || wires[0].Type != "task.create" {
		t.Fatalf("create wire messages = %#v", wires)
	}
	select {
	case record := <-stream:
		if record.Type != "task.created" || record.Revision != 1 {
			t.Fatalf("created event = %#v", record)
		}
	default:
		t.Fatal("create event was not published after commit")
	}

	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move task to pending acceptance: %v", err)
	}
	accepted, err := service.Accept(ctx, application.AcceptTaskCommand{
		TaskID:           created.ID,
		DeviceID:         targetDevice,
		ExpectedRevision: 2,
		ActorID:          string(targetPerson),
	})
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if accepted.Status != task.StatusAccepted || accepted.Revision != 3 || accepted.CurrentAttemptID != nil {
		t.Fatalf("accepted task = %#v", accepted)
	}
	wires, err = store.Repositories().Wire.ListByAggregate(ctx, string(created.ID))
	if err != nil {
		t.Fatalf("list accept wire messages: %v", err)
	}
	if len(wires) != 2 || wires[1].Type != "task.accept" {
		t.Fatalf("accept wire messages = %#v", wires)
	}
	var acceptedPayload wire.TaskStatePayload
	if err := json.Unmarshal(wires[1].Payload, &acceptedPayload); err != nil {
		t.Fatalf("decode accept wire payload: %v", err)
	}
	if acceptedPayload.Attempt != nil {
		t.Fatalf("accept wire leaked local working directory: %#v", acceptedPayload.Attempt)
	}
	select {
	case record := <-stream:
		if record.Type != "task.accepted" || record.Revision != 3 {
			t.Fatalf("accepted event = %#v", record)
		}
	default:
		t.Fatal("accept event was not published after commit")
	}
}

func TestTaskServiceAllowsOnlyOneActiveTaskPerAgent(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-agent-serialization-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	now := time.Date(2026, time.August, 24, 13, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{
		ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex",
		Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}

	service, err := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	create := func(title string) *task.Task {
		t.Helper()
		value, createErr := service.Create(ctx, application.CreateTaskCommand{
			OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson,
			Title: title, Description: "Run task", ExpectedOutput: "A result",
			Execution: task.ExecutionSpec{Profile: "default", TimeoutSeconds: 60},
			Context:   contextbundle.NewBundle("context", nil, now),
		})
		if createErr != nil {
			t.Fatalf("Create %s: %v", title, createErr)
		}
		if err := moveToPendingAcceptance(ctx, store, value.ID, now); err != nil {
			t.Fatalf("move %s to pending acceptance: %v", title, err)
		}
		accepted, acceptErr := service.Accept(ctx, application.AcceptTaskCommand{TaskID: value.ID, DeviceID: targetDevice, ExpectedRevision: 2, ActorID: string(targetPerson)})
		if acceptErr != nil {
			t.Fatalf("Accept %s: %v", title, acceptErr)
		}
		return accepted
	}
	first, second := create("first"), create("second")
	workingDir := t.TempDir()
	type startResult struct {
		value *task.Task
		err   error
	}
	results := make(chan startResult, 2)
	go func() {
		value, startErr := service.Start(ctx, application.StartTaskCommand{TaskID: first.ID, DeviceID: targetDevice, AgentID: agentID, LocalWorkingDir: workingDir, ExpectedRevision: first.Revision})
		results <- startResult{value: value, err: startErr}
	}()
	go func() {
		value, startErr := service.Start(ctx, application.StartTaskCommand{TaskID: second.ID, DeviceID: targetDevice, AgentID: agentID, LocalWorkingDir: workingDir, ExpectedRevision: second.Revision})
		results <- startResult{value: value, err: startErr}
	}()

	successes, busyErrors := 0, 0
	for range 2 {
		result := <-results
		if result.err == nil {
			successes++
			continue
		}
		if errors.Is(result.err, application.ErrAgentBusy) {
			busyErrors++
			continue
		}
		t.Fatalf("Start error = %v, want agent busy for one concurrent start", result.err)
	}
	if successes != 1 || busyErrors != 1 {
		t.Fatalf("concurrent starts = successes %d, busy errors %d; want 1 and 1", successes, busyErrors)
	}
}

func TestTaskServiceStartPublishesContinuousTaskStartRevision(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-task-start-wire-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	now := time.Date(2026, time.August, 24, 14, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{
		ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex",
		Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}

	service, err := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	created, err := service.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson,
		Title: "Start wire", Description: "Check start revision", ExpectedOutput: "continuous",
		Context: contextbundle.NewBundle("context", nil, now),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move task to pending acceptance: %v", err)
	}
	accepted, err := service.Accept(ctx, application.AcceptTaskCommand{TaskID: created.ID, DeviceID: targetDevice, ExpectedRevision: 2, ActorID: string(targetPerson)})
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if _, err := service.BeginExecutionSession(ctx, created.ID, identity.NewAttemptID(), agentID, ""); !errors.Is(err, task.ErrInvalidTransition) {
		t.Fatalf("BeginExecutionSession from accepted state = %v, want invalid transition", err)
	}
	started, err := service.Start(ctx, application.StartTaskCommand{TaskID: created.ID, DeviceID: targetDevice, AgentID: agentID, LocalWorkingDir: t.TempDir(), ExpectedRevision: accepted.Revision})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.Status != task.StatusStarting || started.Revision != 4 || started.CurrentAttemptID == nil {
		t.Fatalf("started task = %#v, want starting/revision 4", started)
	}

	messages, err := store.Repositories().Wire.ListByAggregate(ctx, string(created.ID))
	if err != nil {
		t.Fatalf("list task wire messages: %v", err)
	}
	if len(messages) != 3 || messages[2].Type != "task.start" || messages[2].AggregateRevision != 4 {
		t.Fatalf("task wire messages = %#v, want task.create/task.accept/task.start revisions 1/3/4", messages)
	}
	var payload wire.TaskStatePayload
	if err := json.Unmarshal(messages[2].Payload, &payload); err != nil {
		t.Fatalf("decode task.start payload: %v", err)
	}
	if payload.Event == nil || payload.Event.Type != "task.starting" || payload.Event.Revision != 4 || payload.Attempt == nil || payload.Attempt.LocalWorkingDir != "" {
		t.Fatalf("task.start payload = %#v, local path must not cross the wire", payload)
	}
	if payload.Task == nil || payload.Task.Status != task.StatusStarting || payload.Task.Revision != 4 || payload.Task.AssignedAgentID == nil || *payload.Task.AssignedAgentID != agentID {
		t.Fatalf("task.start task snapshot = %#v", payload.Task)
	}

	if _, err := service.BeginExecutionSession(ctx, started.ID, *started.CurrentAttemptID, agentID, ""); err != nil {
		t.Fatalf("BeginExecutionSession: %v", err)
	}
	afterSession, err := store.Repositories().Tasks.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get task after session: %v", err)
	}
	if afterSession.Revision != 4 || afterSession.Status != task.StatusStarting {
		t.Fatalf("session creation changed task revision = %d/status %s, want 4/starting", afterSession.Revision, afterSession.Status)
	}
	messages, err = store.Repositories().Wire.ListByAggregate(ctx, string(created.ID))
	if err != nil {
		t.Fatalf("list wire messages after session: %v", err)
	}
	if len(messages) != 3 {
		t.Fatalf("session creation emitted an extra task wire message: %#v", messages)
	}
}

func TestPeerSnapshotProjectsSharedAgentsAndOfflineTransition(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-peer-snapshot-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Date(2026, time.August, 24, 12, 30, 0, 0, time.UTC)
	root := t.TempDir()
	if err := store.EnsureLocalNode(ctx, sqlite.BootstrapConfig{DisplayName: "Local", DeviceName: "Local Device", Hostname: "local", OS: "darwin", Arch: "arm64", ListenAddress: "127.0.0.1", Port: 39192, AppVersion: "test", ProtocolVersion: "1", DataDirectory: root, FileDirectory: root}, now); err != nil {
		t.Fatalf("EnsureLocalNode: %v", err)
	}
	localPerson, localDevice, localHub, err := store.GetLocalProfile(ctx)
	if err != nil {
		t.Fatalf("GetLocalProfile: %v", err)
	}
	localAgent := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: localAgent, DeviceID: localDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true, Resume: true, Cancel: true, StreamEvents: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}
	localSnapshot, err := store.LocalPeerSnapshot(ctx)
	if err != nil {
		t.Fatalf("LocalPeerSnapshot: %v", err)
	}
	if localSnapshot.HubID != localHub || len(localSnapshot.Agents) != 1 || localSnapshot.Agents[0].ID != localAgent || !localSnapshot.Agents[0].Shared {
		t.Fatalf("local peer snapshot = %#v", localSnapshot)
	}

	remotePerson, remoteDevice, remoteHub, remoteAgent := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID(), identity.NewAgentID()
	remoteSnapshot := profile.PeerSnapshot{
		SnapshotRevision: 1,
		HubID:            remoteHub,
		Person:           profile.PeerPerson{ID: remotePerson, DisplayName: "Remote", Timezone: "UTC"},
		Device:           profile.PeerDevice{ID: remoteDevice, Name: "Remote Device", Hostname: "remote", OS: "windows", Arch: "amd64", AppVersion: "test"},
		Agents:           []profile.PeerAgent{{ID: remoteAgent, Provider: agent.ProviderCodex, DisplayName: "Remote Codex", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true}}},
		GeneratedAt:      now,
	}
	peerView := application.ConnectionPeerView{HubID: string(remoteHub), PersonID: string(remotePerson), DeviceID: string(remoteDevice), DisplayName: "Remote", DeviceName: "Remote Device", Address: "10.0.0.2", Port: 39192, Status: "online", NetworkStatus: "connected", ConnectionState: "authenticated", AppVersion: "test", ProtocolVersion: "1", LastSeenAt: &now}
	applied, err := store.ApplyPeerSnapshot(ctx, remoteSnapshot, peerView)
	if err != nil {
		t.Fatalf("ApplyPeerSnapshot: %v", err)
	}
	if !applied {
		t.Fatal("first peer snapshot was not applied")
	}
	member, err := store.GetTeamMember(ctx, remotePerson)
	if err != nil {
		t.Fatalf("GetTeamMember: %v", err)
	}
	if !member.CanReceiveTasks || member.CurrentDevice == nil || !member.CurrentDevice.HasSupportedAgent {
		t.Fatalf("remote member after snapshot = %#v", member)
	}
	route, err := store.ResolveTaskRoute(ctx, remotePerson, nil, nil)
	if err != nil || route.HubID != remoteHub || route.DeviceID != remoteDevice {
		t.Fatalf("remote route = %#v err=%v", route, err)
	}
	provider := agent.ProviderCodex
	if _, err := store.ResolveTaskRoute(ctx, remotePerson, &provider, nil); err != nil {
		t.Fatalf("preferred provider route: %v", err)
	}
	provider = agent.ProviderClaudeCode
	if _, err := store.ResolveTaskRoute(ctx, remotePerson, &provider, nil); !errors.Is(err, application.ErrTargetNotFound) {
		t.Fatalf("unsupported preferred provider error = %v, want target-not-found", err)
	}
	if err := store.MarkDiscoveredPeerOffline(ctx, string(remoteHub)); err != nil {
		t.Fatalf("MarkDiscoveredPeerOffline: %v", err)
	}
	member, err = store.GetTeamMember(ctx, remotePerson)
	if err != nil {
		t.Fatalf("GetTeamMember after offline: %v", err)
	}
	if member.CanReceiveTasks || member.PresenceStatus != "offline" {
		t.Fatalf("remote member after offline = %#v", member)
	}
	if _, err := store.ResolveTaskRoute(ctx, localPerson, nil, nil); err == nil {
		t.Fatal("local person unexpectedly has a routable task route")
	}
}

func TestLANIdentityTrustAndSnapshotRevisionsArePersistent(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-lan-state-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	firstIdentity, err := store.LocalIdentity(ctx)
	if err != nil {
		t.Fatalf("LocalIdentity first: %v", err)
	}
	secondIdentity, err := store.LocalIdentity(ctx)
	if err != nil {
		t.Fatalf("LocalIdentity second: %v", err)
	}
	if !bytes.Equal(firstIdentity.PrivateKey, secondIdentity.PrivateKey) || !bytes.Equal(firstIdentity.PublicKey, secondIdentity.PublicKey) {
		t.Fatal("local installation identity changed between loads")
	}
	peerHubID := identity.NewHubID()
	peerPublicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	if err := store.TrustPeerIdentity(ctx, string(peerHubID), peerPublicKey); err != nil {
		t.Fatalf("TrustPeerIdentity first: %v", err)
	}
	trusted, found, err := store.TrustedPeerIdentity(ctx, string(peerHubID))
	if err != nil || !found || !bytes.Equal(trusted, peerPublicKey) {
		t.Fatalf("TrustedPeerIdentity = %x, %t, %v", trusted, found, err)
	}
	if err := store.TrustPeerIdentity(ctx, string(peerHubID), peerPublicKey); err != nil {
		t.Fatalf("TrustPeerIdentity same key: %v", err)
	}
	changedKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("Generate changed key: %v", err)
	}
	if err := store.TrustPeerIdentity(ctx, string(peerHubID), changedKey); err == nil {
		t.Fatal("changed peer identity was trusted")
	}
	localHubID := identity.NewHubID()
	firstRevision, err := store.NextSnapshotRevision(ctx, localHubID)
	if err != nil {
		t.Fatalf("NextSnapshotRevision first: %v", err)
	}
	secondRevision, err := store.NextSnapshotRevision(ctx, localHubID)
	if err != nil {
		t.Fatalf("NextSnapshotRevision second: %v", err)
	}
	if firstRevision != 1 || secondRevision != 2 {
		t.Fatalf("snapshot revisions = %d, %d; want 1, 2", firstRevision, secondRevision)
	}
	remotePerson, remoteDevice := identity.NewPersonID(), identity.NewDeviceID()
	peerView := application.ConnectionPeerView{HubID: string(peerHubID), PersonID: string(remotePerson), DeviceID: string(remoteDevice), Address: "10.0.0.2", Port: 39192, ProtocolVersion: "1", LastSeenAt: timePtrForTest(time.Now().UTC())}
	snapshot := profile.PeerSnapshot{SnapshotRevision: 1, HubID: peerHubID, Person: profile.PeerPerson{ID: remotePerson, DisplayName: "Remote"}, Device: profile.PeerDevice{ID: remoteDevice, Name: "Remote Device"}}
	applied, err := store.ApplyPeerSnapshot(ctx, snapshot, peerView)
	if err != nil || !applied {
		t.Fatalf("ApplyPeerSnapshot first = %t, %v", applied, err)
	}
	applied, err = store.ApplyPeerSnapshot(ctx, snapshot, peerView)
	if err != nil || applied {
		t.Fatalf("duplicate ApplyPeerSnapshot = %t, %v; want false, nil", applied, err)
	}
	snapshot.SnapshotRevision = 2
	snapshot.Person.DisplayName = "Remote Updated"
	applied, err = store.ApplyPeerSnapshot(ctx, snapshot, peerView)
	if err != nil || !applied {
		t.Fatalf("newer ApplyPeerSnapshot = %t, %v", applied, err)
	}
}

func timePtrForTest(value time.Time) *time.Time { return &value }

func TestWireRepositoryReturnsOnlyEachStreamHead(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-wire-head-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Date(2026, time.August, 24, 12, 45, 0, 0, time.UTC)
	hubID := identity.NewHubID()
	first := wire.NewOutbound(hubID, "task.create", "task-1", 1, []byte(`{"revision":1}`), now)
	second := wire.NewOutbound(hubID, "task.accept", "task-1", 2, []byte(`{"revision":2}`), now.Add(time.Second))
	other := wire.NewOutbound(hubID, "task.create", "task-2", 1, []byte(`{"revision":1}`), now.Add(2*time.Second))
	for _, message := range []wire.Message{second, first, other} {
		if err := store.Repositories().Wire.Insert(ctx, message); err != nil {
			t.Fatalf("Insert wire message: %v", err)
		}
	}
	due, err := store.Repositories().Wire.ListDue(ctx, now.Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("ListDue: %v", err)
	}
	if len(due) != 2 || due[0].AggregateID != "task-1" || due[0].AggregateRevision != 1 || due[1].AggregateID != "task-2" {
		t.Fatalf("due stream heads = %#v", due)
	}
	if err := store.Repositories().Wire.MarkAcknowledged(ctx, first.ID, now); err != nil {
		t.Fatalf("MarkAcknowledged: %v", err)
	}
	due, err = store.Repositories().Wire.ListDue(ctx, now.Add(time.Minute), 10)
	if err != nil {
		t.Fatalf("ListDue after acknowledgement: %v", err)
	}
	if len(due) != 2 || due[0].AggregateID != "task-1" || due[0].AggregateRevision != 2 {
		t.Fatalf("due stream heads after acknowledgement = %#v", due)
	}
}

func TestExecutionCoordinatorPersistsAndCompletesProviderSession(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-session-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	now := time.Date(2026, time.August, 24, 13, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{
		ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderCodex, DisplayName: "Codex", Command: "codex",
		Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true, Resume: true, Cancel: true}, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}

	tasks, err := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	created, err := tasks.Create(ctx, application.CreateTaskCommand{
		OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson,
		Title: "Execute task", Description: "Implement the requested change", ExpectedOutput: "A completed implementation",
		Execution: task.ExecutionSpec{TimeoutSeconds: 60}, Context: contextbundle.NewBundle("execution context", nil, now),
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move pending: %v", err)
	}
	workingDir := t.TempDir()
	accepted, err := tasks.Accept(ctx, application.AcceptTaskCommand{TaskID: created.ID, DeviceID: targetDevice, ExpectedRevision: 2, ActorID: string(targetPerson)})
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	started, err := tasks.Start(ctx, application.StartTaskCommand{TaskID: created.ID, DeviceID: targetDevice, AgentID: agentID, LocalWorkingDir: workingDir, ExpectedRevision: accepted.Revision})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.CurrentAttemptID == nil {
		t.Fatal("accepted task has no attempt")
	}

	provider := &fakeProviderAdapter{handle: application.ProviderSessionHandle{ProviderSessionID: "codex-thread-123", PID: 4321}, writeResultFile: true}
	supervisor, err := application.NewExecutionSupervisor(provider)
	if err != nil {
		t.Fatalf("NewExecutionSupervisor: %v", err)
	}
	collector, err := application.NewResultCollector(application.ResultCollectorConfig{FileDirectory: t.TempDir(), OwnerPersonID: targetPerson, Files: filestore.New(), Clock: fixedClock{value: now}})
	if err != nil {
		t.Fatalf("NewResultCollector: %v", err)
	}
	coordinator, err := application.NewExecutionCoordinator(tasks, store, supervisor, collector, filestore.New())
	if err != nil {
		t.Fatalf("NewExecutionCoordinator: %v", err)
	}
	if err := coordinator.Execute(ctx, application.DispatchRequest{TaskID: created.ID, AttemptID: *started.CurrentAttemptID, AgentID: agentID}); err != nil {
		t.Fatalf("Execute: %v", err)
	}

	completed, err := store.Repositories().Tasks.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("get completed task: %v", err)
	}
	if completed.Status != task.StatusCompleted || completed.ResultBundleID == nil || completed.Revision != 6 {
		t.Fatalf("completed task = %#v", completed)
	}
	attempt, err := store.Repositories().Attempts.Get(ctx, *started.CurrentAttemptID)
	if err != nil {
		t.Fatalf("get attempt: %v", err)
	}
	if attempt.SessionID == nil || attempt.Status != string(task.StatusCompleted) || attempt.EndedAt == nil {
		t.Fatalf("completed attempt = %#v", attempt)
	}
	if attempt.LocalWorkingDir != workingDir {
		t.Fatalf("attempt working directory = %q, want %q", attempt.LocalWorkingDir, workingDir)
	}
	session, err := store.Repositories().Sessions.Get(ctx, *attempt.SessionID)
	if err != nil {
		t.Fatalf("get provider session: %v", err)
	}
	if session.AgentID != agentID || session.ProviderSessionID != "codex-thread-123" || session.PID != 4321 || session.Status != string(task.StatusCompleted) || session.EndedAt == nil {
		t.Fatalf("provider session = %#v", session)
	}
	if provider.observedSessionID != session.ID {
		t.Fatalf("provider started before durable session binding: observed=%s persisted=%s", provider.observedSessionID, session.ID)
	}
	if provider.startCalls != 1 || provider.resumeCalls != 0 {
		t.Fatalf("provider calls start=%d resume=%d", provider.startCalls, provider.resumeCalls)
	}
	storedResult, err := store.Repositories().Results.Get(ctx, *completed.ResultBundleID)
	if err != nil {
		t.Fatalf("get result bundle: %v", err)
	}
	if storedResult.Summary != "done" || storedResult.AttemptID != *started.CurrentAttemptID {
		t.Fatalf("result bundle = %#v", storedResult)
	}
	if len(storedResult.Items) != 1 || storedResult.Items[0].ArtifactID == nil {
		t.Fatalf("result bundle artifacts = %#v", storedResult.Items)
	}
	storedArtifact, err := store.Repositories().Artifacts.Get(ctx, *storedResult.Items[0].ArtifactID)
	if err != nil {
		t.Fatalf("get result artifact: %v", err)
	}
	if storedArtifact.Status != artifact.StatusReady || storedArtifact.TaskID == nil || *storedArtifact.TaskID != created.ID {
		t.Fatalf("result artifact = %#v", storedArtifact)
	}
	pending, err := store.ListPendingExecutions(ctx)
	if err != nil {
		t.Fatalf("ListPendingExecutions: %v", err)
	}
	if len(pending) != 0 {
		t.Fatalf("completed execution was recovered: %#v", pending)
	}
}

func TestExecutionCoordinatorResumesPersistedProviderSession(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open("file:relaya-session-resume-test?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	now := time.Date(2026, time.August, 24, 14, 0, 0, 0, time.UTC)
	originPerson, originDevice, originHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	targetPerson, targetDevice, targetHub := identity.NewPersonID(), identity.NewDeviceID(), identity.NewHubID()
	insertProfile(t, ctx, store, originPerson, originDevice, originHub, now)
	insertProfile(t, ctx, store, targetPerson, targetDevice, targetHub, now)
	agentID := identity.NewAgentID()
	if err := store.UpsertAgent(ctx, agent.Endpoint{ID: agentID, DeviceID: targetDevice, Provider: agent.ProviderClaudeCode, DisplayName: "Claude", Command: "claude", Version: "test", Status: "online", Shared: true, Capabilities: agent.Capabilities{Start: true, Resume: true}, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertAgent: %v", err)
	}
	tasks, err := application.NewTaskService(store, store, fixedClock{value: now}, eventbus.New(), application.ExecutionCancellerFunc(func(context.Context, agent.Session) error { return nil }), filestore.New())
	if err != nil {
		t.Fatalf("NewTaskService: %v", err)
	}
	created, err := tasks.Create(ctx, application.CreateTaskCommand{OriginPersonID: originPerson, OriginDeviceID: originDevice, TargetPersonID: targetPerson, Title: "Resume task", Description: "Continue after restart", ExpectedOutput: "done", Execution: task.ExecutionSpec{TimeoutSeconds: 60}, Context: contextbundle.NewBundle("resume context", nil, now)})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := moveToPendingAcceptance(ctx, store, created.ID, now); err != nil {
		t.Fatalf("move pending: %v", err)
	}
	accepted, err := tasks.Accept(ctx, application.AcceptTaskCommand{TaskID: created.ID, DeviceID: targetDevice, ExpectedRevision: 2, ActorID: string(targetPerson)})
	if err != nil {
		t.Fatalf("Accept: task=%#v err=%v", accepted, err)
	}
	started, err := tasks.Start(ctx, application.StartTaskCommand{TaskID: created.ID, DeviceID: targetDevice, AgentID: agentID, LocalWorkingDir: t.TempDir(), ExpectedRevision: accepted.Revision})
	if err != nil || started.CurrentAttemptID == nil {
		t.Fatalf("Start: task=%#v err=%v", started, err)
	}
	session, err := tasks.BeginExecutionSession(ctx, created.ID, *started.CurrentAttemptID, agentID, "")
	if err != nil {
		t.Fatalf("BeginExecutionSession: %v", err)
	}
	if err := tasks.RecordSessionProcess(ctx, created.ID, *started.CurrentAttemptID, session.ID, "claude-session-456", 111); err != nil {
		t.Fatalf("RecordSessionProcess: %v", err)
	}
	if err := tasks.MarkSessionRunning(ctx, created.ID, *started.CurrentAttemptID, session.ID, "claude-session-456", 111, string(agentID)); err != nil {
		t.Fatalf("MarkSessionRunning: %v", err)
	}
	pending, err := store.ListPendingExecutions(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("recoverable executions=%#v err=%v", pending, err)
	}

	provider := &fakeProviderAdapter{handle: application.ProviderSessionHandle{ProviderSessionID: "claude-session-456", PID: 222}}
	supervisor, err := application.NewExecutionSupervisor(provider)
	if err != nil {
		t.Fatalf("NewExecutionSupervisor: %v", err)
	}
	collector, err := application.NewResultCollector(application.ResultCollectorConfig{FileDirectory: t.TempDir(), OwnerPersonID: targetPerson, Files: filestore.New(), Clock: fixedClock{value: now}})
	if err != nil {
		t.Fatalf("NewResultCollector: %v", err)
	}
	coordinator, err := application.NewExecutionCoordinator(tasks, store, supervisor, collector, filestore.New())
	if err != nil {
		t.Fatalf("NewExecutionCoordinator: %v", err)
	}
	if err := coordinator.Execute(ctx, pending[0]); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if provider.startCalls != 0 || provider.resumeCalls != 1 {
		t.Fatalf("provider calls start=%d resume=%d", provider.startCalls, provider.resumeCalls)
	}
	persistedSession, err := store.Repositories().Sessions.Get(ctx, session.ID)
	if err != nil {
		t.Fatalf("get resumed session: %v", err)
	}
	if persistedSession.PID != 222 || persistedSession.ProviderSessionID != "claude-session-456" || persistedSession.Status != string(task.StatusCompleted) {
		t.Fatalf("resumed session = %#v", persistedSession)
	}
}

type fakeProviderAdapter struct {
	handle            application.ProviderSessionHandle
	writeResultFile   bool
	startCalls        int
	resumeCalls       int
	cancelCalls       int
	observedSessionID identity.SessionID
}

func (f *fakeProviderAdapter) Start(_ context.Context, job application.ExecutionJob, sessionID identity.SessionID) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	f.startCalls++
	if job.Session != nil {
		f.observedSessionID = job.Session.ID
	} else {
		f.observedSessionID = sessionID
	}
	if err := writeResultManifest(job.ResultDirectory, f.writeResultFile); err != nil {
		return application.ProviderSessionHandle{}, nil, err
	}
	return f.handle, completedProviderEvents(f.handle.ProviderSessionID), nil
}

func (f *fakeProviderAdapter) Resume(_ context.Context, job application.ExecutionJob, _ agent.Session) (application.ProviderSessionHandle, <-chan application.ProviderEvent, error) {
	f.resumeCalls++
	if err := writeResultManifest(job.ResultDirectory, f.writeResultFile); err != nil {
		return application.ProviderSessionHandle{}, nil, err
	}
	return f.handle, completedProviderEvents(f.handle.ProviderSessionID), nil
}

func (f *fakeProviderAdapter) Cancel(context.Context, agent.Session) error {
	f.cancelCalls++
	return nil
}

func completedProviderEvents(providerSessionID string) <-chan application.ProviderEvent {
	events := make(chan application.ProviderEvent, 3)
	events <- application.ProviderEvent{Type: application.ProviderSessionStarted, ProviderSessionID: providerSessionID}
	events <- application.ProviderEvent{Type: application.ProviderProgress, ProviderSessionID: providerSessionID, Message: "working"}
	events <- application.ProviderEvent{Type: application.ProviderCompleted, ProviderSessionID: providerSessionID, Result: result.Bundle{Summary: "done"}}
	close(events)
	return events
}

func writeResultManifest(directory string, includeFile bool) error {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	manifest := application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{}}
	if includeFile {
		if err := os.WriteFile(filepath.Join(directory, "report.txt"), []byte("provider result file"), 0o600); err != nil {
			return err
		}
		manifest.Files = []application.ResultManifestFile{{Path: "report.txt", Title: "Provider report", MIMEType: "text/plain"}}
	}
	value, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "result-manifest.json"), value, 0o600)
}

var _ application.ProviderAdapter = (*fakeProviderAdapter)(nil)

func insertProfile(t *testing.T, ctx context.Context, store *sqlite.Store, personID identity.PersonID, deviceID identity.DeviceID, hubID identity.HubID, now time.Time) {
	t.Helper()
	if err := store.UpsertPerson(ctx, profile.Person{ID: personID, DisplayName: string(personID), CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertPerson: %v", err)
	}
	if err := store.UpsertDevice(ctx, profile.Device{ID: deviceID, PersonID: personID, Name: "desktop", Hostname: "localhost", OS: "darwin", Arch: "arm64", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertDevice: %v", err)
	}
	if err := store.UpsertHub(ctx, profile.Hub{ID: hubID, DeviceID: deviceID, Address: "127.0.0.1", Port: 7890, AppVersion: "test", ProtocolVersion: "1", Status: "online", UpdatedAt: now}); err != nil {
		t.Fatalf("UpsertHub: %v", err)
	}
}

func moveToPendingAcceptance(ctx context.Context, store *sqlite.Store, id identity.TaskID, now time.Time) error {
	return store.WithinTx(ctx, func(repos application.Repositories) error {
		value, err := repos.Tasks.Get(ctx, id)
		if err != nil {
			return err
		}
		if err := value.Transition(task.StatusPendingAcceptance, now); err != nil {
			return err
		}
		return repos.Tasks.Update(ctx, value)
	})
}

var _ application.Clock = fixedClock{}
