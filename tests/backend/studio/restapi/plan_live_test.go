//go:build studio_live

package restapi_test

import (
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"log/slog"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

// Opt in with -tags studio_live. Uses real, authenticated local CLIs in a
// disposable project. Project trust registrations go into a temporary file.
func TestLiveCodexAntigravityReview(t *testing.T) {
	codex, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	agy, err := exec.LookPath("agy")
	if err != nil {
		t.Fatal(err)
	}
	runtime, _ := runtimeFixtureWithCommands(t, 128, nil, drivers.CommandConfig{Executable: codex}, drivers.CommandConfig{Executable: agy})
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	base := "/rooms/" + room.ID
	add := func(kind string) chatroom.RoomAgent {
		return dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", base+"/agents", jsonBody(t, map[string]string{"agent_type": kind, "display_name": kind}), 201))
	}
	author, reviewer := add("codex"), add("antigravity")
	requestRuntime(t, handler, "PATCH", base+"/orchestration", jsonBody(t, map[string]any{"host_agent_id": author.ID, "max_handoff_hops": 1}), 200)
	input := "@{" + author.ID + ":codex} 读取 README.md，为演练只写一个词的报告。交给 @{" + reviewer.ID + ":antigravity} 核验。只规划两个只读节点，核验设置一次返工并返回第一个节点。首次核验要求补充第二个词并给出 YAML verdict: needs_fix，复核修订稿后给出 YAML verdict: pass。"
	plan := dataOf[chatroom.ExecutionPlan](t, requestRuntime(t, handler, "POST", base+"/plans/draft", jsonBody(t, map[string]any{"room_id": room.ID, "session_id": room.ActiveSessionID, "client_submission_id": "live-review", "encoded_text": input}), 200))
	if len(plan.Nodes) != 2 || plan.Status != chatroom.PlanStatusDraft {
		t.Fatalf("unexpected host draft: %+v", plan)
	}
	requestRuntime(t, handler, "POST", base+"/plans/"+plan.ID+"/confirm", jsonBody(t, map[string]any{"revision": plan.Revision}), 200)
	until := time.Now().Add(6 * time.Minute)
	for time.Now().Before(until) {
		plans := dataOf[struct {
			Plans []chatroom.ExecutionPlan `json:"plans"`
		}](t, requestRuntime(t, handler, "GET", base+"/plans", "", 200))
		current := plans.Plans[0]
		if current.Status == chatroom.PlanStatusPaused {
			t.Fatalf("plan paused: %+v", current.Nodes)
		}
		if current.Status == chatroom.PlanStatusCompleted {
			if len(current.Nodes) != 4 || current.Nodes[3].Verdict != chatroom.VerdictPass {
				t.Fatalf("review cycle incomplete: %+v", current.Nodes)
			}
			verifyLivePlanEvidence(t, handler, base, current, author.ID, reviewer.ID)
			t.Log("four real node turns completed; three isolated native sessions; all four artifacts readable")
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("timed out waiting for review")
}

func verifyLivePlanEvidence(t *testing.T, handler http.Handler, base string, plan chatroom.ExecutionPlan, authorID, reviewerID string) {
	t.Helper()
	detail := dataOf[struct {
		Room   chatroom.Room        `json:"room"`
		Agents []chatroom.RoomAgent `json:"agents"`
	}](t, requestRuntime(t, handler, "GET", base, "", 200))
	sessions := make(map[string]string)
	for _, member := range detail.Agents {
		sessions[member.ID] = member.ProviderSessionID
	}
	if sessions[authorID] == "" || sessions[reviewerID] == "" || sessions[authorID] == sessions[reviewerID] || detail.Room.HostProviderSessionID == "" || detail.Room.HostProviderSessionID == sessions[authorID] || detail.Room.HostProviderSessionID == sessions[reviewerID] {
		t.Fatal("host and both workers must have isolated provider sessions")
	}
	history := dataOf[struct {
		Messages []chatroom.RoomMessage `json:"messages"`
	}](t, requestRuntime(t, handler, "GET", base+"/messages", "", 200))
	expected := []string{authorID, reviewerID, authorID, reviewerID}
	for index, node := range plan.Nodes {
		if node.AgentID != expected[index] {
			t.Fatalf("wrong worker for node %s", node.ID)
		}
		matched := false
		for _, msg := range history.Messages {
			if msg.ID != node.MessageID {
				continue
			}
			for _, event := range msg.TraceSteps {
				if event.Type == agentruntime.SessionStarted && event.ProviderSessionID == sessions[node.AgentID] {
					matched = true
				}
			}
		}
		if !matched {
			t.Fatalf("missing native session receipt for node %s", node.ID)
		}
		result := dataOf[struct {
			Content string `json:"content"`
		}](t, requestRuntime(t, handler, "GET", base+"/plans/"+plan.ID+"/nodes/"+node.ID+"/artifact", "", 200))
		if !strings.Contains(result.Content, "verdict: "+string(node.Verdict)) || !strings.Contains(result.Content, plan.SessionID) {
			t.Fatalf("missing provenance or verdict on %s", node.ID)
		}
	}
}
