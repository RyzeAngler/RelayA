package provider_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/provider"
)

func TestCommandRunnerCapturesCodexThreadAndFinalResult(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"codex-thread-test"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"implementation complete"}}'
printf '%s\n' '{"type":"turn.completed"}'
`)
	runner := provider.NewCommandRunner()
	handle, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if handle.PID <= 0 || handle.ProviderSessionID != "" {
		t.Fatalf("initial handle = %#v", handle)
	}
	var providerSessionID, summary string
	for event := range events {
		if event.Type == application.ProviderSessionStarted {
			providerSessionID = event.ProviderSessionID
		}
		if event.Type == application.ProviderCompleted {
			summary = event.Result.Summary
		}
		if event.Type == application.ProviderFailed {
			t.Fatalf("provider failed: %s %s", event.Code, event.Message)
		}
	}
	if providerSessionID != "codex-thread-test" || summary != "implementation complete" {
		t.Fatalf("session=%q summary=%q", providerSessionID, summary)
	}
}

func TestCommandRunnerDoesNotLeakManagementTokensToProvider(t *testing.T) {
	t.Setenv("SUXUAN_API_TOKEN", "hub-secret")
	t.Setenv("SUXUAN_STUDIO_API_TOKEN", "studio-secret")
	t.Setenv("SUXUAN_PROVIDER_NATIVE", "preserved")
	script := executableScript(t, `#!/bin/sh
[ -z "$SUXUAN_API_TOKEN" ] && [ -z "$SUXUAN_STUDIO_API_TOKEN" ] && [ "$SUXUAN_PROVIDER_NATIVE" = preserved ] || exit 42
printf '%s\n' '{"type":"thread.started","thread_id":"safe-environment"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"credentials isolated"}}'
printf '%s\n' '{"type":"turn.completed"}'
`)
	runner := provider.NewCommandRunner()
	_, events, err := runner.Start(t.Context(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
	if err != nil {
		t.Fatal(err)
	}
	completed := false
	for event := range events {
		if event.Type == application.ProviderFailed {
			t.Fatalf("provider environment boundary failed: %s", event.Message)
		}
		completed = completed || event.Type == application.ProviderCompleted
	}
	if !completed {
		t.Fatal("provider did not prove isolated native environment")
	}
}

func TestCommandRunnerSeparatesMultipleFinalTextFragments(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"codex-multi-result"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"first"}}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"second"}}'
printf '%s\n' '{"type":"turn.completed"}'
`)
	runner := provider.NewCommandRunner()
	_, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	var summary string
	for event := range events {
		if event.Type == application.ProviderCompleted {
			summary = event.Result.Summary
		}
	}
	if summary != "first\n\nsecond" {
		t.Fatalf("summary = %q, want explicit fragment separator", summary)
	}
}

func TestCommandRunnerResumesExactClaudeSession(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
[ "$1" = "-p" ] && [ "$5" = "--resume" ] && [ "$6" = "claude-session-test" ] || exit 41
printf '%s\n' '{"type":"system","subtype":"init","session_id":"claude-session-test"}'
printf '%s\n' '{"type":"result","subtype":"success","session_id":"claude-session-test","is_error":false,"result":"resumed result"}'
`)
	runner := provider.NewCommandRunner()
	session := agent.Session{ID: identity.NewSessionID(), ProviderSessionID: "claude-session-test"}
	handle, events, err := runner.Resume(context.Background(), application.ExecutionJob{Provider: agent.ProviderClaudeCode, Command: script, Prompt: "continue", Timeout: 5 * time.Second}, session)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if handle.ProviderSessionID != session.ProviderSessionID || handle.PID <= 0 {
		t.Fatalf("resume handle = %#v", handle)
	}
	var summary string
	for event := range events {
		if event.ProviderSessionID != session.ProviderSessionID {
			t.Fatalf("event session = %q", event.ProviderSessionID)
		}
		if event.Type == application.ProviderCompleted {
			summary = event.Result.Summary
		}
		if event.Type == application.ProviderFailed {
			t.Fatalf("provider failed: %s %s", event.Code, event.Message)
		}
	}
	if summary != "resumed result" {
		t.Fatalf("summary = %q", summary)
	}
}

func TestCommandRunnerRejectsEmptyResumePrompt(t *testing.T) {
	runner := provider.NewCommandRunner()
	_, _, err := runner.Resume(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: "codex"}, agent.Session{ID: identity.NewSessionID(), ProviderSessionID: "session"})
	if err == nil || !strings.Contains(err.Error(), "resume prompt is empty") {
		t.Fatalf("Resume empty prompt error = %v, want explicit validation error", err)
	}
}

func TestCommandRunnerResumesExactCodexSession(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
[ "$1" = "exec" ] && [ "$2" = "resume" ] && [ "$5" = "codex-session-test" ] || exit 42
printf '%s\n' '{"type":"thread.started","thread_id":"codex-session-test"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"resumed result"}}'
printf '%s\n' '{"type":"turn.completed"}'
`)
	runner := provider.NewCommandRunner()
	session := agent.Session{ID: identity.NewSessionID(), ProviderSessionID: "codex-session-test"}
	handle, events, err := runner.Resume(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "continue", Timeout: 5 * time.Second}, session)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if handle.ProviderSessionID != session.ProviderSessionID || handle.PID <= 0 {
		t.Fatalf("resume handle = %#v", handle)
	}
	var summary string
	for event := range events {
		if event.Type == application.ProviderCompleted {
			summary = event.Result.Summary
		}
		if event.Type == application.ProviderFailed {
			t.Fatalf("provider failed: %s %s", event.Code, event.Message)
		}
	}
	if summary != "resumed result" {
		t.Fatalf("summary = %q", summary)
	}
}

func TestCommandRunnerRejectsCancellationForInactiveSession(t *testing.T) {
	runner := provider.NewCommandRunner()
	err := runner.Cancel(context.Background(), agent.Session{ID: identity.NewSessionID()})
	if !errors.Is(err, application.ErrSessionNotActive) {
		t.Fatalf("Cancel = %v, want ErrSessionNotActive", err)
	}
}

func TestCommandRunnerReportsProviderErrors(t *testing.T) {
	tests := []struct {
		name        string
		agentType   string
		output      string
		wantCode    string
		wantMessage string
	}{
		{
			name:        "codex",
			agentType:   "codex",
			output:      `{"type":"turn.failed","error":{"message":"model failed"}}`,
			wantCode:    "CODEX_FAILED",
			wantMessage: "model failed",
		},
		{
			name:        "claude",
			agentType:   "claude",
			output:      `{"type":"result","subtype":"error","session_id":"claude-error-session","is_error":true,"result":"permission denied"}`,
			wantCode:    "CLAUDE_FAILED",
			wantMessage: "permission denied",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			script := executableScript(t, "#!/bin/sh\nprintf '%s\\n' '"+test.output+"'\n")
			runner := provider.NewCommandRunner()
			provider := agent.ProviderCodex
			if test.agentType == "claude" {
				provider = agent.ProviderClaudeCode
			}
			_, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: provider, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
			if err != nil {
				t.Fatalf("Start: %v", err)
			}
			var failure *application.ProviderEvent
			for event := range events {
				if event.Type == application.ProviderFailed {
					value := event
					failure = &value
				}
			}
			if failure == nil {
				t.Fatal("provider did not report a failure event")
			}
			if failure.Code != test.wantCode || failure.Message != test.wantMessage {
				t.Fatalf("failure = %#v, want code=%q message=%q", failure, test.wantCode, test.wantMessage)
			}
		})
	}
}

func TestCommandRunnerRejectsSuccessfulProcessWithoutFinalOutput(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"codex-no-output"}'
printf '%s\n' '{"type":"turn.completed"}'
`)
	runner := provider.NewCommandRunner()
	_, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	failure := readFailure(t, events)
	if failure.Code != "PROVIDER_OUTPUT_MISSING" {
		t.Fatalf("failure code = %q, want PROVIDER_OUTPUT_MISSING", failure.Code)
	}
}

func TestCommandRunnerRejectsOutputAboveConfiguredLimit(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"codex-large-output"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"12345"}}'
printf '%s\n' '{"type":"turn.completed"}'
`)
	runner := provider.NewCommandRunner()
	runner.MaxOutputBytes = 4
	_, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	failure := readFailure(t, events)
	if failure.Code != "PROVIDER_OUTPUT_TOO_LARGE" {
		t.Fatalf("failure code = %q, want PROVIDER_OUTPUT_TOO_LARGE", failure.Code)
	}
}

func TestCommandRunnerRejectsProcessWithoutTerminalEvent(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"codex-no-terminal"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'
`)
	runner := provider.NewCommandRunner()
	_, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	failure := readFailure(t, events)
	if failure.Code != "PROVIDER_OUTPUT_MISSING" || failure.Message != "provider exited successfully without a terminal event" {
		t.Fatalf("failure = %#v", failure)
	}
}

func TestCommandRunnerRejectsMalformedJSONL(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' 'not-json'
`)
	runner := provider.NewCommandRunner()
	_, events, err := runner.Start(context.Background(), application.ExecutionJob{Provider: agent.ProviderCodex, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	failure := readFailure(t, events)
	if failure.Code != "PROVIDER_STREAM_PROTOCOL_ERROR" || !strings.Contains(failure.Message, "codex provider emitted invalid JSONL at line 1 (not-json)") {
		t.Fatalf("failure = %#v", failure)
	}
}

func readFailure(t *testing.T, events <-chan application.ProviderEvent) application.ProviderEvent {
	t.Helper()
	var failure *application.ProviderEvent
	for event := range events {
		if event.Type == application.ProviderFailed {
			value := event
			failure = &value
		}
		if event.Type == application.ProviderCompleted {
			t.Fatalf("provider unexpectedly completed: %#v", event.Result)
		}
	}
	if failure == nil {
		t.Fatal("provider did not report a failure event")
	}
	return *failure
}

func executableScript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "provider-fixture.sh")
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatalf("write provider fixture: %v", err)
	}
	return path
}
