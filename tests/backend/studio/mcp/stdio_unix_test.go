//go:build unix

package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/suxuan/suxuan/src/backend/studio/application"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	ipc "github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/localrpc"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/gitinspect"
	repo "github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/sqlite"
	connection "github.com/suxuan/suxuan/src/backend/studio/infrastructure/sqlite"
)

type health struct{}

func (health) CheckHealth(context.Context) error { return nil }
func runGit(t *testing.T, root string, args ...string) {
	t.Helper()
	output, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("Git: %v %s", err, output)
	}
}
func TestStudioMCPStdioUnixIPCRoundTripReadOnlyToolsAndEOF(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "studio-mcp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	root := filepath.Join(dir, "project")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "init", "--quiet")
	readme := filepath.Join(root, "README.md")
	if err := os.WriteFile(readme, []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", "--", "README.md")
	runGit(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(readme, []byte("verified diff\n"), 0600); err != nil {
		t.Fatal(err)
	}
	db, err := connection.Open(ctx, filepath.Join(dir, "studio.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	projects, err := repo.NewProjectsRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	rooms, err := repo.NewRoomsRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := repo.NewMessagesRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	consensus, err := repo.NewConsensusRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	project, err := projects.CreateProject(ctx, chatroom.Project{Name: "fixture", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	room, err := rooms.CreateRoom(ctx, chatroom.Room{ProjectID: project.ID, Title: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := messages.AppendMessage(ctx, chatroom.RoomMessage{RoomID: room.ID, SenderKind: "user", ContentMarkdown: "persisted user", Status: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := messages.AppendMessage(ctx, chatroom.RoomMessage{RoomID: room.ID, SenderKind: "system", ContentMarkdown: "streaming placeholder", Status: "streaming"}); err != nil {
		t.Fatal(err)
	}
	if _, err := consensus.SaveConsensus(ctx, chatroom.ConsensusItem{ProjectID: project.ID, Category: "decision", Title: "confirmed decision", Content: "agreed content"}); err != nil {
		t.Fatal(err)
	}
	reader, err := application.NewStudioReader(projects, rooms, messages, consensus, gitinspect.New())
	if err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(dir, "studio.sock")
	serverCtx, stopServer := context.WithCancel(ctx)
	server, err := ipc.NewReadOnly(endpoint, health{}, reader, stopServer, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Serve(serverCtx) }()
	t.Cleanup(func() {
		stopServer()
		select {
		case err := <-serverDone:
			if !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("IPC did not stop")
		}
	})
	deadline := time.Now().Add(time.Second)
	for {
		if _, err := os.Stat(endpoint); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("IPC not ready")
		}
		time.Sleep(5 * time.Millisecond)
	}
	binary := filepath.Join(dir, "suxuan-studio-mcp")
	workspace, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./src/backend/cmd/suxuan-studio-mcp")
	build.Dir = workspace
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v %s", err, output)
	}
	command := exec.Command(binary, "-ipc", endpoint)
	var stderr bytes.Buffer
	command.Stderr = &stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "test"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: command, TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatalf("stdio initialize: %v %s", err, stderr.String())
	}
	t.Cleanup(func() {
		if session != nil {
			if err := session.Close(); err != nil {
				t.Error(err)
			}
		}
	})
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
			t.Fatalf("tool is not explicitly read-only: %+v", tool)
		}
	}
	sort.Strings(names)
	expected := []string{"studio_read_consensus", "studio_read_git_diff", "studio_read_messages"}
	if !reflect.DeepEqual(names, expected) {
		t.Fatalf("unexpected tool surface: %v", names)
	}
	calls := []struct {
		name     string
		args     map[string]any
		expected string
	}{{"studio_read_consensus", map[string]any{"project_id": project.ID}, "confirmed decision"}, {"studio_read_messages", map[string]any{"room_id": room.ID, "after_seq": 0}, "persisted user"}, {"studio_read_git_diff", map[string]any{"project_id": project.ID}, "+verified diff"}}
	for _, call := range calls {
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: call.name, Arguments: call.args})
		if err != nil || result.IsError {
			t.Fatalf("tool %s: %+v %v", call.name, result, err)
		}
		encoded, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(encoded), call.expected) || strings.Contains(string(encoded), "streaming placeholder") {
			t.Fatalf("tool %s incorrect result: %s", call.name, encoded)
		}
	}
	empty, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "studio_read_messages", Arguments: map[string]any{"room_id": room.ID, "after_seq": first.Seq}})
	if err != nil || empty.IsError {
		t.Fatalf("after_seq: %+v %v", empty, err)
	}
	encoded, err := json.Marshal(empty.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"items":[]`) {
		t.Fatalf("after_seq did not filter committed history: %s", encoded)
	}
	invalid, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "studio_read_messages", Arguments: map[string]any{"room_id": room.ID, "after_seq": -1}})
	if err == nil && (invalid == nil || !invalid.IsError) {
		t.Fatal("negative cursor accepted")
	}
	missing, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "studio_read_consensus", Arguments: map[string]any{"project_id": "missing"}})
	if err != nil {
		t.Fatal(err)
	}
	if !missing.IsError {
		t.Fatal("backend NOT_FOUND was hidden")
	}
	missingJSON, err := json.Marshal(missing)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(missingJSON), "NOT_FOUND") {
		t.Fatalf("backend error detail lost: %s", missingJSON)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	unavailable, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "studio_read_consensus", Arguments: map[string]any{"project_id": project.ID}})
	if err != nil || !unavailable.IsError {
		t.Fatalf("backend database failure: %+v %v", unavailable, err)
	}
	unavailableJSON, err := json.Marshal(unavailable)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unavailableJSON), "BACKEND_ERROR") || !strings.Contains(string(unavailableJSON), "database is closed") {
		t.Fatalf("backend error was swallowed: %s", unavailableJSON)
	}

	if err := session.Close(); err != nil {
		t.Fatalf("stdio EOF close: %v %s", err, stderr.String())
	}
	session = nil
	if command.ProcessState == nil || !command.ProcessState.Success() {
		t.Fatalf("CLI needed forced termination: %+v %s", command.ProcessState, stderr.String())
	}
	eofCtx, eofCancel := context.WithTimeout(ctx, 3*time.Second)
	defer eofCancel()
	eofCommand := exec.CommandContext(eofCtx, binary, "-ipc", endpoint)
	eofCommand.Stdin = strings.NewReader("")
	if output, err := eofCommand.CombinedOutput(); err != nil {
		t.Fatalf("CLI failed to exit naturally on stdin EOF: %v %s", err, output)
	}
	invalidCommand := exec.CommandContext(ctx, binary, "-ipc", "relative.sock")
	output, err := invalidCommand.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "absolute") {
		t.Fatalf("relative IPC accepted: %s %v", output, err)
	}
}
