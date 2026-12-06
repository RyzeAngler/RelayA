//go:build studio_live

package restapi_test

import (
	"log/slog"
	"os/exec"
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
	input := "@{" + author.ID + ":codex} 读取 README.md 写一份短报告，再交给 @{" + reviewer.ID + ":antigravity} 读取前一位的报告并写一句核验意见"
	run := dataOf[chatroom.Run](t, requestRuntime(t, handler, "POST", base+"/runs", jsonBody(t, map[string]any{"session_id": room.ActiveSessionID, "content_markdown": input, "client_submission_id": "live-review", "delivery_mode": "files"}), 200))
	if len(run.Turns) != 2 || len(run.Edges) != 1 {
		t.Fatalf("unexpected dependency graph: %+v", run)
	}
	until := time.Now().Add(6 * time.Minute)
	for time.Now().Before(until) {
		runs := dataOf[struct{ Runs []chatroom.Run }](t, requestRuntime(t, handler, "GET", base+"/runs", "", 200)).Runs
		for _, current := range runs {
			if current.ID != run.ID || current.DerivedStatus() == "running" {
				continue
			}
			if current.DerivedStatus() != "completed" {
				t.Fatalf("review failed: %+v", current)
			}
			for _, turn := range current.Turns {
				if len(turn.Deliveries) == 0 {
					t.Fatalf("no artifact: %+v", turn)
				}
				artifact := dataOf[struct{ Content string }](t, requestRuntime(t, handler, "GET", base+"/runs/"+run.ID+"/turns/"+turn.ID+"/artifact", "", 200))
				if artifact.Content == "" {
					t.Fatal("empty artifact")
				}
			}
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("timed out waiting for review")
}
