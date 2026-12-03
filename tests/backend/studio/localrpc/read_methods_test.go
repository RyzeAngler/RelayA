//go:build unix

package localrpc_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/localapi"
	client "github.com/suxuan/suxuan/src/backend/pkg/localrpc"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/inbound/localrpc"
)

type readFixture struct{}

func (readFixture) ReadConsensus(_ context.Context, id string) ([]chatroom.ConsensusItem, error) {
	if id == "failure" {
		return nil, errors.New("fixture consensus backend unavailable")
	}
	if id != "project" {
		return nil, chatroom.ErrNotFound
	}
	return []chatroom.ConsensusItem{{ID: "consensus", ProjectID: id, Title: "confirmed"}}, nil
}
func (readFixture) ReadMessages(_ context.Context, id string, after int64) ([]chatroom.RoomMessage, error) {
	if id != "room" {
		return nil, chatroom.ErrNotFound
	}
	if after >= 2 {
		return []chatroom.RoomMessage{}, nil
	}
	return []chatroom.RoomMessage{{ID: "message", RoomID: id, Seq: 2, ContentMarkdown: "peer reply", Status: "completed"}}, nil
}
func (readFixture) ReadGitDiff(_ context.Context, id string) (chatroom.GitDiff, error) {
	if id != "project" {
		return chatroom.GitDiff{}, chatroom.ErrNotFound
	}
	return chatroom.GitDiff{Status: []string{"README.md"}, Diff: "+fixture", Stat: "README.md | 1 +"}, nil
}
func readEndpoint(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "studio-read-")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(dir, "studio.sock")
	ctx, cancel := context.WithCancel(context.Background())
	server, err := localrpc.NewReadOnly(endpoint, healthChecker{}, readFixture{}, cancel, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("IPC stop: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("IPC did not stop")
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(endpoint); err == nil {
			return endpoint
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("IPC did not start")
	return ""
}
func TestStudioReadOnlyIPCExactMethodsValidationAndBackendErrors(t *testing.T) {
	endpoint := readEndpoint(t)
	rpc := client.Client{Endpoint: endpoint}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	calls := []struct {
		method string
		params any
		want   string
	}{{"studio.read_consensus", map[string]any{"project_id": "project"}, "confirmed"}, {"studio.read_messages", map[string]any{"room_id": "room", "after_seq": 1}, "peer reply"}, {"studio.read_git_diff", map[string]any{"project_id": "project"}, "+fixture"}}
	for _, call := range calls {
		request, err := localapi.NewRequest("read", call.method, call.params)
		if err != nil {
			t.Fatal(err)
		}
		var result any
		if err := rpc.Call(ctx, request, &result); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(fmt.Sprint(result), call.want) {
			t.Fatalf("%s result: %#v", call.method, result)
		}
	}
	invalid := []struct {
		method string
		params any
		code   string
	}{{"studio.read_consensus", map[string]any{"project_id": ""}, "INVALID_PARAMS"}, {"studio.read_consensus", map[string]any{"project_id": "project", "path": "/private"}, "INVALID_PARAMS"}, {"studio.read_messages", map[string]any{"room_id": "room", "after_seq": -1}, "INVALID_PARAMS"}, {"studio.read_messages", []string{"room"}, "INVALID_PARAMS"}, {"studio.read_git_diff", nil, "INVALID_PARAMS"}, {"studio.write_consensus", map[string]any{}, "METHOD_NOT_FOUND"}, {"studio.read_consensus", map[string]any{"project_id": "missing"}, "NOT_FOUND"}, {"studio.read_consensus", map[string]any{"project_id": "failure"}, "fixture consensus backend unavailable"}}
	for _, call := range invalid {
		request, err := localapi.NewRequest("invalid", call.method, call.params)
		if err != nil {
			t.Fatal(err)
		}
		var result any
		err = rpc.Call(ctx, request, &result)
		if err == nil || !strings.Contains(err.Error(), call.code) {
			t.Fatalf("%s %#v: %v", call.method, call.params, err)
		}
	}
}
