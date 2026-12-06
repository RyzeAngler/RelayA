package restapi_test

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

func TestStudioCreateEmptyConversationWithOptionalHost(t *testing.T) {
	// Creation probes a CLI version but must never start an agent turn.
	versionCLI, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	runtime, _ := runtimeFixtureWithCodex(t, 64, nil, drivers.CommandConfig{Executable: versionCLI})
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	path := "/projects/" + project.ID + "/rooms"
	create := func(title, hostType string, wantStatus int) chatroom.Room {
		t.Helper()
		body := map[string]any{"title": title, "host_agent_type": hostType,
			"agents": []map[string]string{{"agent_type": "codex", "display_name": "Codex"}}}
		response := requestRuntime(t, handler, "POST", path, jsonBody(t, body), wantStatus)
		if wantStatus != 201 {
			return chatroom.Room{}
		}
		return dataOf[chatroom.Room](t, response)
	}
	create("", "antigravity", 400)
	room := create("", "codex", 201)
	detail := dataOf[struct {
		Room   chatroom.Room
		Agents []chatroom.RoomAgent
	}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID, "", 200))
	if room.Title != "新会话" || len(detail.Agents) != 1 || room.HostAgentID != detail.Agents[0].ID || detail.Room.HostAgentID != room.HostAgentID || room.NextSeq != 1 || room.AlwaysUseHost {
		t.Fatalf("unexpected fresh conversation: %+v", detail)
	}
	manual := create("新会话", "", 201)
	if manual.HostAgentID != "" {
		t.Fatal("room unexpectedly assigned a host")
	}
	requestRuntime(t, handler, "POST", "/rooms/"+manual.ID+"/messages", `{"content_markdown":"保留自定义名称"}`, 201)
	rooms := dataOf[struct{ Rooms []chatroom.RoomSummary }](t, requestRuntime(t, handler, "GET", path, "", 200))
	if len(rooms.Rooms) != 2 {
		t.Fatalf("failed creation left a room: %+v", rooms.Rooms)
	}
	for _, value := range rooms.Rooms {
		if value.Title != "新会话" || len(value.MemberAgentTypes) != 1 || value.MemberAgentTypes[0] != "codex" {
			t.Fatalf("unexpected room summary: %+v", value)
		}
	}
}

func TestStudioRESTWorkspaceCRUDConsensusCASAndReadOnlyGitDiff(t *testing.T) {
	handler := newServer(t, nil).Handler()
	project, root := httpProject(t, handler)
	requestRuntime(t, handler, "POST", "/projects", jsonBody(t, map[string]any{"name": "duplicate", "root_path": root}), 409)
	project = dataOf[chatroom.Project](t, requestRuntime(t, handler, "PATCH", "/projects/"+project.ID, `{"name":"renamed","budget_limit_usd":25}`, 200))
	if project.Name != "renamed" || project.BudgetLimitUSD != 25 {
		t.Fatalf("project update: %+v", project)
	}
	requestRuntime(t, handler, "GET", "/projects/"+project.ID, "", 200)
	projects := dataOf[struct {
		Projects []chatroom.Project `json:"projects"`
	}](t, requestRuntime(t, handler, "GET", "/projects", "", 200))
	if len(projects.Projects) != 1 {
		t.Fatalf("project list: %+v", projects)
	}
	room := httpRoom(t, handler, project.ID)
	requestRuntime(t, handler, "GET", "/projects/"+project.ID+"/rooms", "", 200)
	agent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"Agent","model_name":"fixture-model"}`, 201))
	if agent.ID == "" || agent.ContextOccupancyStatus != "unknown" {
		t.Fatalf("agent: %+v", agent)
	}
	requestRuntime(t, handler, "GET", "/rooms/"+room.ID, "", 200)
	requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/agents", "", 200)
	user := dataOf[chatroom.RoomMessage](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", `{"content_markdown":"stored without a mention"}`, 201))
	if user.SenderKind != "user" || user.Status != "completed" {
		t.Fatalf("user message: %+v", user)
	}
	listed := dataOf[struct {
		Messages []chatroom.RoomMessage `json:"messages"`
	}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/messages", "", 200))
	if len(listed.Messages) != 1 {
		t.Fatalf("unmentioned message executed a driver: %+v", listed)
	}
	empty := dataOf[struct {
		Messages []chatroom.RoomMessage `json:"messages"`
	}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/messages?after_seq="+strconv.FormatInt(user.Seq, 10), "", 200))
	if len(empty.Messages) != 0 {
		t.Fatal("after_seq did not filter history")
	}
	item := dataOf[chatroom.ConsensusItem](t, requestRuntime(t, handler, "POST", "/projects/"+project.ID+"/consensus", jsonBody(t, map[string]any{"category": "decision", "title": "first", "content": "confirmed", "pinned": true, "source_message_id": user.ID}), 201))
	if item.Revision != 1 {
		t.Fatalf("initial revision: %+v", item)
	}
	updated := dataOf[chatroom.ConsensusItem](t, requestRuntime(t, handler, "PATCH", "/consensus/"+item.ID, `{"revision":1,"title":"second"}`, 200))
	if updated.Revision != 2 || updated.Title != "second" {
		t.Fatalf("CAS update: %+v", updated)
	}
	requestRuntime(t, handler, "PATCH", "/consensus/"+item.ID, `{"revision":1,"title":"stale overwrite"}`, 409)
	consensus := dataOf[struct {
		Items []chatroom.ConsensusItem `json:"items"`
	}](t, requestRuntime(t, handler, "GET", "/projects/"+project.ID+"/consensus", "", 200))
	if len(consensus.Items) != 1 || consensus.Items[0].Title != "second" {
		t.Fatalf("stale CAS overwrote state: %+v", consensus)
	}
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("HTTP verified diff\n"), 0600); err != nil {
		t.Fatal(err)
	}
	diff := dataOf[chatroom.GitDiff](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/git-diff", "", 200))
	if !strings.Contains(diff.Diff, "+HTTP verified diff") || len(diff.Status) != 1 || diff.Truncated {
		t.Fatalf("Git read: %+v", diff)
	}
	requestRuntime(t, handler, "DELETE", "/consensus/"+item.ID, "", 200)
	requestRuntime(t, handler, "DELETE", "/room-agents/"+agent.ID, "", 200)
	requestRuntime(t, handler, "DELETE", "/rooms/"+room.ID, "", 200)
	requestRuntime(t, handler, "GET", "/rooms/"+room.ID, "", 404)
	requestRuntime(t, handler, "DELETE", "/projects/"+project.ID, "", 200)
	requestRuntime(t, handler, "GET", "/projects/"+project.ID, "", 404)
}

func TestStudioRESTBuiltinMemberSettingsAcceptOfflineModelsAndValidateDriverFlags(t *testing.T) {
	handler := newServer(t, nil).Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	member := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents",
		`{"agent_type":"codex","display_name":"Local","model_name":"private-route","reasoning_effort":"xhigh","fast_mode":true}`, 201))
	if member.ModelName != "private-route" || !member.FastMode || member.ReasoningEffort != "xhigh" {
		t.Fatalf("CLI overrides not persisted: %+v", member)
	}
	path := "/room-agents/" + member.ID
	requestRuntime(t, handler, "PATCH", path, `{"reasoning_effort":"unknown"}`, 400)
	reset := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "PATCH", path, `{"model_name":"","reasoning_effort":"","fast_mode":false}`, 200))
	if reset.ModelName != "" || reset.ReasoningEffort != "" || reset.FastMode {
		t.Fatalf("native defaults not restored: %+v", reset)
	}
}

func TestStudioRESTMissingNativeCLIProducesFailedMessageAndPreservesCursor(t *testing.T) {
	handler := newServer(t, nil).Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	agent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"Unavailable"}`, 201))
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/runs", directRunBody(t, room, agent, "execute missing native CLI"), 200)
	deadline := time.Now().Add(3 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		values := dataOf[struct {
			Messages []chatroom.RoomMessage `json:"messages"`
		}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/messages", "", 200))
		for _, value := range values.Messages {
			if value.SenderKind == "agent" && value.Status == "failed" {
				found = true
				if value.ContentMarkdown != "" || len(value.TraceSteps) == 0 {
					t.Fatalf("failure had fake output or no diagnostic: %+v", value)
				}
			}
		}
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !found {
		t.Fatal("missing CLI never became failed")
	}
	var roomState struct {
		Agents []chatroom.RoomAgent `json:"agents"`
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		roomState = dataOf[struct {
			Agents []chatroom.RoomAgent `json:"agents"`
		}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID, "", 200))
		if len(roomState.Agents) == 1 && roomState.Agents[0].TurnStatus == "error" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(roomState.Agents) != 1 || roomState.Agents[0].TurnStatus != "error" || roomState.Agents[0].LastError == "" || roomState.Agents[0].LastSyncedSeq != 0 || roomState.Agents[0].ProviderSessionID != "" {
		t.Fatalf("failed CLI state: %+v", roomState)
	}

	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/cancel", "", 200)
	requestRuntime(t, handler, "POST", "/room-agents/"+agent.ID+"/stop-turn", "", 200)
	requestRuntime(t, handler, "POST", "/room-agents/"+agent.ID+"/new-session", "", 502)
}

func TestStudioRESTUsageOnEmptyDatabase(t *testing.T) {
	handler := newServer(t, nil).Handler()
	overview := dataOf[usage.Overview](t, requestRuntime(t, handler, "GET", "/usage/overview", "", 200))
	if len(overview.Agents) != 0 || overview.TotalTokens != 0 {
		t.Fatalf("empty usage: %+v", overview)
	}
	for _, agent := range overview.Agents {
		if agent.Context.Status != "unknown" {
			t.Fatalf("fabricated context occupancy: %+v", agent)
		}
	}
	summary := dataOf[usage.AgentSummary](t, requestRuntime(t, handler, "GET", "/usage/agents/codex/summary?project_id=none&room_agent_id=none", "", 200))
	if summary.AgentType != "codex" || summary.TotalTokens != 0 {
		t.Fatalf("usage filter: %+v", summary)
	}
	requestRuntime(t, handler, "GET", "/usage/agents/codex/capabilities?kind=tool", "", 200)
	requestRuntime(t, handler, "POST", "/usage/refresh", "", 200)
}

func TestMachineAgentConfigurationRoutesAreAbsent(t *testing.T) {
	handler := newServer(t, nil).Handler()
	requestRuntime(t, handler, "GET", "/agents/codex/config", "", 404)
	requestRuntime(t, handler, "PATCH", "/agents/codex/config", `{"model":"global"}`, 404)

}

func TestStudioRESTRejectsMalformedWorkspaceTypesAndQueries(t *testing.T) {
	handler := newServer(t, nil).Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	for _, path := range []string{"/rooms/" + room.ID + "/messages?after_seq=-1", "/rooms/" + room.ID + "/messages?after_seq=abc", "/rooms/" + room.ID + "/messages?after_seq=1.2", "/usage/agents/unknown/summary", "/usage/agents/codex/capabilities?kind=unknown"} {
		requestRuntime(t, handler, "GET", path, "", 400)
	}
	for _, body := range []string{`null`, `{"content_markdown":3}`, `{"content_markdown":"text","agent_ids":"codex"}`, `{"content_markdown":"text","unknown":true}`, `{"content_markdown":""}`, `{"content_markdown":"text","agent_ids":["not-in-room"]}`} {
		requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/messages", body, 400)
	}
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"unknown","display_name":"Unsupported"}`, 400)
	requestRuntime(t, handler, "GET", "/rooms/missing/messages", "", 404)
	requestRuntime(t, handler, "POST", "/projects/missing/rooms", `{"title":"missing"}`, 404)
	requestRuntime(t, handler, "PATCH", "/projects/"+project.ID, `{"budget_limit_usd":-1}`, 400)
}

func TestStudioRESTBusyWorkspaceRemovalReturnsConflictWithoutDroppingQueuedTurn(t *testing.T) {
	runtime, gate := runtimeFixtureState(t, 64)
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	agent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"queued"}`, 201))
	release, err := gate.Acquire(context.Background(), agent.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/runs", directRunBody(t, room, agent, "wait behind gate"), 200)
	for _, path := range []string{"/room-agents/" + agent.ID, "/rooms/" + room.ID, "/projects/" + project.ID} {
		requestRuntime(t, handler, "DELETE", path, "", 409)
	}
	requestRuntime(t, handler, "POST", "/room-agents/"+agent.ID+"/stop-turn", "", 200)
	deadline := time.Now().Add(3 * time.Second)
	cancelled := false
	for time.Now().Before(deadline) {
		values := dataOf[struct {
			Messages []chatroom.RoomMessage `json:"messages"`
		}](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/messages", "", 200))
		done := false
		for _, message := range values.Messages {
			if message.SenderKind == "agent" && message.Status == "cancelled" {
				done = true
			}
		}
		if done {
			cancelled = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !cancelled {
		t.Fatal("queued turn did not persist cancellation")
	}
	release()
	deleted := false
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		response := runtimeResponse(handler, "DELETE", "/room-agents/"+agent.ID, "")
		if response.Code == 200 {
			deleted = true
			break
		}
		if response.Code != 409 {
			t.Fatalf("unexpected post-cancel deletion: %d %s", response.Code, response.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !deleted {
		t.Fatal("idle agent remained busy after cancellation completed")
	}
	requestRuntime(t, handler, "DELETE", "/projects/"+project.ID, "", 200)
}

func TestStudioRESTInvalidProjectDirectoryReturnsUsefulValidationReason(t *testing.T) {
	handler := newServer(t, nil).Handler()
	response := requestRuntime(t, handler, "POST", "/projects", jsonBody(t, map[string]string{"name": "missing directory", "root_path": filepath.Join(t.TempDir(), "missing")}), 400)
	if !strings.Contains(response.Body.String(), "无法检查项目目录") || strings.Contains(response.Body.String(), "Studio operation failed") {
		t.Fatalf("project validation reason hidden: %s", response.Body.String())
	}
	values := dataOf[struct {
		Projects []chatroom.Project `json:"projects"`
	}](t, requestRuntime(t, handler, "GET", "/projects", "", 200))
	if len(values.Projects) != 0 {
		t.Fatal("failed project registration left a durable project")
	}
}

func TestSessionMemoryAndRunListRoutesAreScopedToCurrentConversation(t *testing.T) {
	runtime := runtimeFixture(t)
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	h := server.Handler()
	p, root := httpProject(t, h)
	r := httpRoom(t, h, p.ID)
	base := "/rooms/" + r.ID + "/sessions/" + r.ActiveSessionID
	const input = `{"request_id":"b8ee0b43-f1bd-4a48-83ab-55c512d1f287","content":"统一对齐交付字段"}`
	requestRuntime(t, h, "POST", base+"/memory", input, 200)
	requestRuntime(t, h, "POST", base+"/memory", input, 200)
	memory := dataOf[struct {
		Entries []struct{ Agent, Timestamp, Content string }
	}](t, requestRuntime(t, h, "GET", base+"/memory", "", 200))
	if len(memory.Entries) != 1 || memory.Entries[0].Agent != "user" || memory.Entries[0].Content != "统一对齐交付字段" {
		t.Fatal(memory)
	}
	data, err := os.ReadFile(filepath.Join(root, "docs", ".suxuan", r.ActiveSessionID, "memory.jsonl"))
	if err != nil || !strings.Contains(string(data), memory.Entries[0].Timestamp) {
		t.Fatalf("missing file entry: %v", err)
	}
	graph := dataOf[struct{ Runs []chatroom.Run }](t, requestRuntime(t, h, "GET", "/rooms/"+r.ID+"/runs", "", 200))
	if graph.Runs == nil || len(graph.Runs) != 0 {
		t.Fatal(graph)
	}
	requestRuntime(t, h, "POST", "/rooms/"+r.ID+"/sessions/old/memory", input, 409)
	item := base + "/memory/b8ee0b43-f1bd-4a48-83ab-55c512d1f287"
	patch := `{"request_id":"ecb7e9c2-d186-4e37-9ae3-0edfc7f6ad72","expected_version":1,"content":"调整后的约束"}`
	changed := dataOf[struct {
		ID, Status, Digest string
		Version            int
	}](t, requestRuntime(t, h, "PATCH", item, patch, 200))
	if changed.Version != 2 || changed.Status != "edited" || len(changed.Digest) != 64 {
		t.Fatal(changed)
	}
	requestRuntime(t, h, "PATCH", item, strings.Replace(patch, "ecb7e9c2", "3cb7e9c2", 1), 409)
	requestRuntime(t, h, "PATCH", item, strings.Replace(patch, "调整后的约束", " ", 1), 400)
	remove := `{"request_id":"d98f50c1-993b-47b7-bc55-5857cbfc6f5b","expected_version":2}`
	requestRuntime(t, h, "DELETE", item, remove, 200)
	requestRuntime(t, h, "DELETE", item, remove, 200)
	requestRuntime(t, h, "DELETE", item, strings.Replace(remove, "d98f50c1", "a98f50c1", 1), 404)
	requestRuntime(t, h, "POST", base+"/memory", input, 409)
	requestRuntime(t, h, "PATCH", item, patch, 200)
	data, err = os.ReadFile(filepath.Join(root, "docs", ".suxuan", r.ActiveSessionID, "memory.jsonl"))
	if err != nil || len(data) != 0 {
		t.Fatalf("native file after delete: %q, %v", data, err)
	}

}
