//go:build unix

package drivers_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

func TestDeepSeekSubagentBodyStaysOutOfPrimaryTextAndUnmeteredAssistantHasNoToolStep(t *testing.T) {
	driver, _, _ := deepseekFixtureDriver(t, "child_assistant")
	var text string
	var childUsage, childTool bool
	err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(event agentruntime.NormalizedStreamEvent) error {
		if event.Type == agentruntime.TextDelta {
			text += event.Text
		}
		if event.Type == agentruntime.ToolStep && event.Name == "assistant/message" {
			t.Error("unmetered assistant created redundant ToolStep")
		}
		if event.Type == agentruntime.RawUsage && strings.Contains(string(event.RawJSON), "fixture-child-session") {
			childUsage = true
		}
		if event.Type == agentruntime.ToolStep && event.Name == "mcp_child_probe" {
			childTool = true
		}
		return nil
	})
	if err != nil || text != "answer" || !childUsage || !childTool {
		t.Fatalf("child text leaked or subordinate telemetry lost: text=%q usage=%v tool=%v err=%v", text, childUsage, childTool, err)
	}
}

func TestDeepSeekValidatesRequestsBeforeLaunching(t *testing.T) {
	for _, mode := range []string{"relative directory", "missing directory", "option session", "option model", "empty prompt", "nil consumer"} {
		t.Run(mode, func(t *testing.T) {
			driver, _, trace := deepseekFixtureDriver(t, "")
			request := agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}
			emit := func(agentruntime.NormalizedStreamEvent) error { return nil }
			switch mode {
			case "relative directory":
				request.WorkingDir = "relative"
			case "missing directory":
				request.WorkingDir = filepath.Join(t.TempDir(), "missing")
			case "option session":
				request.ProviderSessionID = "--new"
			case "option model":
				request.Model = "--option"
			case "empty prompt":
				request.Prompt = " "
			case "nil consumer":
				emit = nil
			}
			if err := driver.RunTurn(t.Context(), request, emit); err == nil {
				t.Fatal("invalid request accepted")
			}
			if _, err := os.Stat(trace); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid request launched SDK: %v", err)
			}
		})
	}
}

func TestDeepSeekEarlyExitDoesNotAttemptShutdownOnBrokenPipe(t *testing.T) {
	driver, _, trace := deepseekFixtureDriver(t, "early_exit")
	err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(agentruntime.NormalizedStreamEvent) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "before answering initialize") || strings.Contains(err.Error(), "shutdown") || strings.Contains(err.Error(), "broken pipe") {
		t.Fatalf("early exit obscured by cleanup noise: %v", err)
	}
	requests := deepseekReadRequests(t, trace)
	if len(requests) != 1 || requests[0].Method != "initialize" {
		t.Fatalf("called an exited SDK: %+v", requests)
	}
}

func TestDeepSeekShutdownTimeoutPreservesProcessErrorChain(t *testing.T) {
	driver, _, _ := deepseekFixtureDriver(t, "shutdown_hang")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	var terminal agentruntime.EventType
	err := driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(event agentruntime.NormalizedStreamEvent) error { terminal = event.Type; return nil })
	var exit *exec.ExitError
	if err == nil || !strings.Contains(err.Error(), "shutdown timed out") || !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &exit) || terminal != agentruntime.Unconfirmed {
		t.Fatalf("shutdown timeout lost process error: %v", err)
	}
}

func TestDeepSeekInitializeReadsInstalledSDKProfileAndHonorsEnvironment(t *testing.T) {
	t.Setenv("DSH_PROVIDER", "")
	t.Setenv("DSH_MODEL", "")
	t.Setenv("SUXUAN_STUDIO_DEEPSEEK_PROVIDER", "")
	for _, configured := range []bool{false, true} {
		t.Run(map[bool]string{false: "native default", true: "explicit environment"}[configured], func(t *testing.T) {
			driver, _, trace := deepseekFixtureDriver(t, "")
			if configured {
				executable, _ := os.Executable()
				var err error
				driver, err = drivers.NewDeepSeekHarness(drivers.CommandConfig{Executable: executable, Environment: append(os.Environ(), "SUXUAN_DSH_FIXTURE=1", "DSH_HOME="+t.TempDir(), "SUXUAN_DSH_TRACE="+trace, "DSH_PROVIDER=custom-provider", "DSH_MODEL=custom-model")})
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(agentruntime.NormalizedStreamEvent) error { return nil }); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(trace)
			if err != nil {
				t.Fatal(err)
			}
			var frame struct{ Params map[string]json.RawMessage }
			if err := json.Unmarshal([]byte(strings.Split(string(data), "\n")[0]), &frame); err != nil {
				t.Fatal(err)
			}
			if configured {
				if string(frame.Params["provider"]) != `"custom-provider"` || string(frame.Params["model"]) != `"custom-model"` {
					t.Fatalf("configured provider/model ignored: %s", data)
				}
			} else {
				if string(frame.Params["provider"]) != `"native-fixture-provider"` || string(frame.Params["model"]) != `"native-fixture-model"` {
					t.Fatalf("native SDK settings overridden: %s", data)
				}
			}
		})
	}
}

func TestDeepSeekExplicitProviderAndTurnModelOverrideEnvironment(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(t.TempDir(), "rpc.jsonl")
	driver, err := drivers.NewDeepSeekHarness(drivers.CommandConfig{Executable: executable, Provider: "configured-provider", Environment: append(os.Environ(), "SUXUAN_DSH_FIXTURE=1", "DSH_HOME="+t.TempDir(), "SUXUAN_DSH_TRACE="+trace, "SUXUAN_STUDIO_DEEPSEEK_PROVIDER=environment-provider", "DSH_PROVIDER=native-environment-provider", "DSH_MODEL=environment-model")})
	if err != nil {
		t.Fatal(err)
	}
	if err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer", Model: "turn-model"}, func(agentruntime.NormalizedStreamEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	var frame struct {
		Params struct{ Provider, Model string }
	}
	if err := json.Unmarshal([]byte(strings.Split(string(data), "\n")[0]), &frame); err != nil {
		t.Fatal(err)
	}
	if frame.Params.Provider != "configured-provider" || frame.Params.Model != "turn-model" {
		t.Fatalf("explicit route overridden: %+v", frame.Params)
	}
}

func TestDeepSeekSDKCannotInheritManagementTokens(t *testing.T) {
	t.Setenv("SUXUAN_API_TOKEN", "fixture-hub-token")
	t.Setenv("SUXUAN_STUDIO_API_TOKEN", "fixture-studio-token")
	driver, _, _ := deepseekFixtureDriver(t, "")
	if err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(agentruntime.NormalizedStreamEvent) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestDeepSeekOnlyCompletesAttributedNativeWork(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		event agentruntime.EventType
		cause error
	}{
		{"", agentruntime.Completed, nil},
		{"foreign-claim", agentruntime.Unconfirmed, agentruntime.ErrUnconfirmed},
		{"aborted", agentruntime.Cancelled, context.Canceled},
		{"blocked", agentruntime.WaitingForInput, agentruntime.ErrAwaitingInput},
		{"max-tokens", agentruntime.LimitReached, agentruntime.ErrLimitReached},
		{"interrupted", agentruntime.Interrupted, agentruntime.ErrInterrupted},
		{"forked", agentruntime.Interrupted, agentruntime.ErrInterrupted},
		{"unknown-ending", agentruntime.Unconfirmed, agentruntime.ErrUnconfirmed},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Parallel()
			driver, _, _ := deepseekFixtureDriver(t, tc.mode)
			var last agentruntime.NormalizedStreamEvent
			err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(e agentruntime.NormalizedStreamEvent) error { last = e; return nil })
			if !errors.Is(err, tc.cause) || last.Type != tc.event {
				t.Fatalf("terminal=%s, err=%v", last.Type, err)
			}
			if (last.FinalText == "answer") != (tc.event == agentruntime.Completed) {
				t.Fatalf("unowned or missing final: %q", last.FinalText)
			}
			if tc.event == agentruntime.Cancelled && !cancellationLeavesOnly(err) {
				t.Fatal("cancel returned an unrelated process failure", err)
			}
		})
	}
}

func TestDeepSeekAnswersAReverseRequestWhileSessionWaitIsInFlight(t *testing.T) {
	driver, _, _ := deepseekFixtureDriver(t, "approval")
	var pending application.NativeInteractions
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	answers := 0
	err := driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "write a file", Interact: pending.Request("room", "agent")}, func(event agentruntime.NormalizedStreamEvent) error {
		if event.Type == agentruntime.WaitingForInput && event.Name == "interaction_requested" {
			open := pending.Pending("room")
			if len(open) != 1 {
				return errors.New("native request not available to the user")
			}
			answers++
			return pending.Answer("room", open[0].ID, agentruntime.InteractionAnswer{Outcome: "rejected"})
		}
		return nil
	})
	if !errors.Is(err, agentruntime.ErrAwaitingInput) || answers != 1 || len(pending.Pending("room")) != 0 {
		t.Fatalf("denial did not return to SDK: answers=%d err=%v", answers, err)
	}
}
