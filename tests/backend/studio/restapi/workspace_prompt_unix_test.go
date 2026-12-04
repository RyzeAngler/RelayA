//go:build !windows

package restapi_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/restapi"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

func TestDirectMemberTurnDeliversVerbatimBodyToCLIStdin(t *testing.T) {
	dir := t.TempDir()
	cli := filepath.Join(dir, "codex")
	// This CLI exposes its actual stdin as a file and echoes only protocol events.
	const script = "#!/bin/sh\nset -eu\ncat > \"$INPUT_FILE\"\nprintf '%s\\n' '{\"type\":\"thread.started\",\"thread_id\":\"fixed-id\"}' '{\"type\":\"turn.completed\"}'\n"
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "stdin")
	runtime, _ := runtimeFixtureWithCodex(t, 64, nil, drivers.CommandConfig{Executable: cli, Environment: []string{"INPUT_FILE=" + input}})
	server, err := restapi.New(restapi.Config{Address: "127.0.0.1:19199", Token: "secret", Logger: slog.Default()}, healthChecker{}, runtime)
	if err != nil {
		t.Fatal(err)
	}
	handler := server.Handler()
	project, _ := httpProject(t, handler)
	room := httpRoom(t, handler, project.ID)
	agent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"codex","display_name":"Agent"}`, 201))
	for round, body := range []string{" @Agent  原始正文\r\n\t  结尾 \n", "\n  第二轮有引用 a@b.com\n\n"} {
		request := application.PostMessageRequest{ContentMarkdown: body, AgentIDs: []string{agent.ID}}
		message, err := runtime.Workspace.PostMessage(t.Context(), room.ID, request)
		if err != nil {
			t.Fatal(err)
		}
		if message.ContentMarkdown != body {
			t.Fatalf("stored %q, want %q", message.ContentMarkdown, body)
		}
		deadline := time.Now().Add(5 * time.Second)
		for {
			list := dataOf[struct{ Messages []chatroom.RoomMessage }](t, requestRuntime(t, handler, "GET", "/rooms/"+room.ID+"/messages", "", 200))
			finished := false
			for _, reply := range list.Messages {
				if reply.ReplyToMessageID != message.ID {
					continue
				}
				if reply.Status == "failed" {
					t.Fatalf("CLI failed: %+v", reply.TraceSteps)
				}
				if reply.Status != "completed" {
					continue
				}
				for _, event := range reply.TraceSteps {
					if event.Type == agentruntime.ContextSynced {
						t.Fatal("CLI received a single message but Studio recorded a context sync")
					}
				}
				finished = true
			}
			if finished {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("CLI turn did not commit")
			}
			time.Sleep(10 * time.Millisecond)
		}
		got, err := os.ReadFile(input)
		if round == 0 {
			before, raw, ok := strings.Cut(string(got), strings.TrimSpace(chatroom.StageDeliveryTemplate)+"\n\n")
			if !ok || !strings.Contains(before, "docs/.suxuan/"+room.ActiveSessionID+"/codex/") || !strings.Contains(before, "memory.jsonl") {
				t.Fatalf("initial CLI stdin missing session instructions: %q", got)
			}
			got = []byte(raw)
		}
		if err != nil || string(got) != body {
			t.Fatalf("CLI stdin = %q, want %q, err = %v", got, body, err)
		}
	}
}
