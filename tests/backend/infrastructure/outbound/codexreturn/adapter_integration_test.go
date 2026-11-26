//go:build integration && unix

package codexreturn_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/infrastructure/outbound/codexreturn"
)

// This launches a separate empty runtime and performs initialize + a read-only
// queue/list for a nonexistent ID. It cannot send a message or start a model.
func TestIsolatedCodex0154UnixHandshakeAndQueueList(t *testing.T) {
	binary, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command(binary, "--version").Output()
	if err != nil || string(bytes.TrimSpace(version)) != "codex-cli 0.154.0" {
		t.Fatalf("requires Codex 0.154.0, got %q, %v", version, err)
	}
	directory, err := os.MkdirTemp("", "ra-real-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(directory)
	directory, err = filepath.EvalSymlinks(directory)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(directory, "codex-home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(directory, "server.sock")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "app-server", "--listen", "unix://"+socket)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + directory, "CODEX_HOME=" + home, "TMPDIR=" + directory}
	command.Dir = directory
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	command.WaitDelay = time.Second
	defer func() {
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		cancel()
		_ = command.Wait()
	}()
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("isolated Codex socket did not become available")
		case <-time.After(20 * time.Millisecond):
		}
	}
	adapter, err := codexreturn.New(codexreturn.Config{ProfileRef: "isolated-test", Endpoint: "unix://" + socket,
		CodexHome: home, ServerVersion: "0.154.0", ThreadIDs: []string{testThread}})
	if err != nil {
		t.Fatal(err)
	}
	capability, err := adapter.Check(ctx, testThread)
	if err != nil || capability.Available || capability.ProfileRef == "" || capability.Reason != "thread_not_found" {
		t.Fatalf("real isolated Check = %+v, %v", capability, err)
	}
	t.Log("codex-cli 0.154.0 Unix WebSocket initialize accepted with exact home/version, thread/queue/list classified isolated nonexistent UUID as thread_not_found")
}
