//go:build !windows

package provider_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/provider"
)

func TestCommandRunnerCancellationStopsUnixProcessGroup(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
trap '' TERM
sleep 30 &
printf '%s\n' '{"type":"thread.started","thread_id":"ready"}'
wait
	`)
	runner := provider.NewCommandRunner()
	sessionID := identity.NewSessionID()
	handle, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: time.Minute}, sessionID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitForProviderSessionStarted(t, events)
	if err := runner.Cancel(context.Background(), agent.Session{ID: identity.NewSessionID()}); !errors.Is(err, application.ErrSessionNotActive) {
		// The wrong session must not cancel the live process or report success.
		t.Fatalf("Cancel wrong session = %v, want ErrSessionNotActive", err)
	}
	if err := runner.Cancel(context.Background(), agent.Session{ID: sessionID}); err != nil {
		t.Fatalf("Cancel live session: %v", err)
	}
	cancelled := false
	for event := range events {
		if event.Type == application.ProviderCancelled {
			cancelled = true
		}
	}
	if !cancelled {
		t.Fatal("cancellation closed the provider stream without a cancellation event")
	}
	waitForProcessGroupExit(t, handle.PID)
}

func TestCommandRunnerTimeoutStopsUnixProcessGroup(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"ready"}'
sleep 30
`)
	runner := provider.NewCommandRunner()
	handle, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 100 * time.Millisecond}, identity.NewSessionID())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitForProviderSessionStarted(t, events)
	failure := readFailure(t, events)
	if failure.Code != "PROVIDER_TIMEOUT" {
		t.Fatalf("failure code = %q, want PROVIDER_TIMEOUT", failure.Code)
	}
	waitForProcessGroupExit(t, handle.PID)
}

func TestCommandRunnerUsesPersistedPIDForInactiveCancellation(t *testing.T) {
	command := exec.Command("sleep", "30")
	if err := command.Start(); err != nil {
		t.Fatalf("start untracked process: %v", err)
	}
	waited := false
	t.Cleanup(func() {
		if waited {
			return
		}
		if err := command.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("cleanup untracked process: %v", err)
		}
		if _, err := command.Process.Wait(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("wait untracked process: %v", err)
		}
	})
	runner := provider.NewCommandRunner()
	session := agent.Session{ID: identity.NewSessionID(), PID: command.Process.Pid}
	if err := runner.Cancel(context.Background(), session); !errors.Is(err, application.ErrSessionProcessUntracked) {
		t.Fatalf("Cancel live untracked process = %v, want ErrSessionProcessUntracked", err)
	}
	if err := command.Process.Kill(); err != nil {
		t.Fatalf("kill untracked process: %v", err)
	}
	if _, err := command.Process.Wait(); err != nil {
		t.Fatalf("wait untracked process: %v", err)
	}
	waited = true
	if err := runner.Cancel(context.Background(), session); err != nil {
		t.Fatalf("Cancel exited persisted process: %v", err)
	}
}

func TestCommandRunnerConcurrentCancellationSharesCleanupResult(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
trap '' TERM
printf '%s\n' '{"type":"thread.started","thread_id":"ready"}'
sleep 30
`)
	runner := provider.NewCommandRunner()
	sessionID := identity.NewSessionID()
	_, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: time.Minute}, sessionID)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitForProviderSessionStarted(t, events)
	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			results <- runner.Cancel(context.Background(), agent.Session{ID: sessionID})
		}()
	}
	close(start)
	group.Wait()
	close(results)
	for cancelErr := range results {
		if cancelErr != nil {
			t.Fatalf("concurrent Cancel: %v", cancelErr)
		}
	}
	for range events {
	}
}

func TestCommandRunnerCancelledContextDoesNotStartProcess(t *testing.T) {
	workingDir := t.TempDir()
	script := executableScript(t, "#!/bin/sh\nprintf started > started\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runner := provider.NewCommandRunner()
	handle, events, err := runner.Start(ctx, application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, WorkingDir: workingDir, Prompt: "work"}, identity.NewSessionID())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start with cancelled context = %v, want context.Canceled", err)
	}
	if handle.PID != 0 || events != nil {
		t.Fatalf("cancelled Start returned process handle %#v and events %v", handle, events)
	}
	if _, err := os.Stat(filepath.Join(workingDir, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled Start process marker: %v, want absent", err)
	}
}

func waitForProviderSessionStarted(t *testing.T, events <-chan application.ProviderEvent) {
	t.Helper()
	select {
	case event, ok := <-events:
		if !ok || event.Type != application.ProviderSessionStarted {
			t.Fatalf("provider readiness event = %#v, stream open = %v", event, ok)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provider fixture did not become ready")
	}
}

func waitForProcessGroupExit(t *testing.T, pid int) {
	t.Helper()
	// Orphaned children may briefly remain zombies until the system reaps them.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(-pid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process group %d still exists after termination: %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
