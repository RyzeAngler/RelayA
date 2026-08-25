package provider_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/relaya/relaya/src/backend/application"
	"github.com/relaya/relaya/src/backend/domain/agent"
	"github.com/relaya/relaya/src/backend/domain/identity"
	"github.com/relaya/relaya/src/backend/infrastructure/outbound/provider"
)

func TestCommandRunnerCapturesCodexThreadAndFinalResult(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"thread.started","thread_id":"codex-thread-test"}'
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"implementation complete"}}'
printf '%s\n' '{"type":"turn.completed"}'
`)
	runner := provider.NewCommandRunner()
	handle, events, err := runner.Start(context.Background(), application.ExecutionJob{AgentType: "codex", Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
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

func TestCommandRunnerResumesExactClaudeSession(t *testing.T) {
	script := executableScript(t, `#!/bin/sh
printf '%s\n' '{"type":"system","subtype":"init","session_id":"claude-session-test"}'
printf '%s\n' '{"type":"result","subtype":"success","session_id":"claude-session-test","is_error":false,"result":"resumed result"}'
`)
	runner := provider.NewCommandRunner()
	session := agent.Session{ID: identity.NewSessionID(), ProviderSessionID: "claude-session-test"}
	handle, events, err := runner.Resume(context.Background(), application.ExecutionJob{AgentType: "claude", Command: script, ResumePrompt: "continue", Timeout: 5 * time.Second}, session)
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
			_, events, err := runner.Start(context.Background(), application.ExecutionJob{AgentType: test.agentType, Command: script, Prompt: "work", Timeout: 5 * time.Second}, identity.NewSessionID())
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

func executableScript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "provider-fixture.sh")
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatalf("write provider fixture: %v", err)
	}
	return path
}
