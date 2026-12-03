package restapi_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestOrdinaryDirectoryCreatesRoomAndRegistersAgents(t *testing.T) {
	handler := newServer(t, nil).Handler()
	path := t.TempDir()
	project := dataOf[chatroom.Project](t, requestRuntime(t, handler, "POST", "/projects", jsonBody(t, map[string]string{"root_path": path}), 201))
	if project.IsGitRepo || project.GitBranch != "" {
		t.Fatalf("non-Git project: %+v", project)
	}
	room := dataOf[chatroom.Room](t, requestRuntime(t, handler, "POST", "/projects/"+project.ID+"/rooms", `{"title":"普通目录","agents":[{"agent_type":"codex","display_name":"Codex"}]}`, 201))
	if room.ProjectSync["codex"].Status != "registered" {
		t.Fatalf("room synchronization: %+v", room.ProjectSync)
	}
	data, err := os.ReadFile(room.ProjectSync["codex"].Target)
	if err != nil || !strings.Contains(string(data), `[projects."`+project.RootPath+`"]`) || !strings.Contains(string(data), `trust_level = "trusted"`) {
		t.Fatalf("Codex config: %q, %v", data, err)
	}
	agent := dataOf[chatroom.RoomAgent](t, requestRuntime(t, handler, "POST", "/rooms/"+room.ID+"/agents", `{"agent_type":"antigravity","display_name":"Antigravity"}`, 201))
	if agent.ProjectSync == nil || agent.ProjectSync.Status != "cwd_only" {
		t.Fatalf("member synchronization: %+v", agent.ProjectSync)
	}
	for _, route := range []string{"/projects/" + project.ID + "/diff", "/rooms/" + room.ID + "/git-diff"} {
		diff := dataOf[json.RawMessage](t, requestRuntime(t, handler, "GET", route, "", 200))
		if string(diff) != `{"is_git_repo":false,"branch":"","diff":""}` {
			t.Fatalf("non-Git diff: %s", diff)
		}
	}
}
