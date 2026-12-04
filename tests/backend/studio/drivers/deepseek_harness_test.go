//go:build unix

package drivers_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

func deepseekFixtureDriver(t *testing.T, mode string) (*drivers.DeepSeekHarnessDriver, string, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "native-dsh")
	trace := filepath.Join(t.TempDir(), "rpc.jsonl")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	driver, err := drivers.NewDeepSeekHarness(drivers.CommandConfig{Executable: executable, Environment: append(os.Environ(),
		"SUXUAN_DSH_FIXTURE=1", "SUXUAN_DSH_FIXTURE_MODE="+mode, "DSH_HOME="+home, "SUXUAN_DSH_TRACE="+trace)})
	if err != nil {
		t.Fatal(err)
	}
	return driver, home, trace
}

func TestDeepSeekThreeTurnsResumeFixedSessionAndReleaseNativeLock(t *testing.T) {
	driver, home, trace := deepseekFixtureDriver(t, "")
	request := agentruntime.TurnRequest{RoomAgentID: "room-agent", WorkingDir: t.TempDir(), Prompt: "  @原文\n\t下一行\r\n  "}
	var events []agentruntime.NormalizedStreamEvent
	for turn := range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		events = nil
		err := driver.RunTurn(ctx, request, func(event agentruntime.NormalizedStreamEvent) error { events = append(events, event); return nil })
		cancel()
		if err != nil {
			t.Fatalf("turn %d: %v", turn+1, err)
		}
		var captured string
		for _, event := range events {
			if event.Type == agentruntime.SessionStarted {
				captured = event.ProviderSessionID
			}
		}
		if captured == "" || (turn > 0 && captured != request.ProviderSessionID) {
			t.Fatalf("session changed at turn %d: %q", turn, captured)
		}
		request.ProviderSessionID = captured
		if len(events) == 0 || events[len(events)-1].Type != agentruntime.Completed {
			t.Fatalf("turn did not complete: %+v", events)
		}
		deepseekAssertUnlocked(t, filepath.Join(home, "sessions", captured, "session.lock"))
	}
	requests := deepseekReadRequests(t, trace)
	counts := map[string]int{}
	for _, frame := range requests {
		counts[frame.Method]++
		if frame.Method == "session/resume" || frame.Method == "session/prompt" {
			if frame.Params.SessionID != request.ProviderSessionID {
				t.Fatalf("wrong fixed session in %s: %q", frame.Method, frame.Params.SessionID)
			}
		}
		if frame.Method == "session/prompt" && (len(frame.Params.ContentBlocks) != 1 || frame.Params.ContentBlocks[0].Text != request.Prompt) {
			t.Fatalf("SDK changed user content: %+v", frame.Params.ContentBlocks)
		}
	}
	if counts["initialize"] != 3 || counts["session/prompt"] != 3 || counts["session/resume"] != 2 || counts["session/wait"] != 3 || counts["shutdown"] != 3 {
		t.Fatalf("RPC sequence counts = %#v", counts)
	}
	assertDeepseekNormalizedEvents(t, events)
}

func TestDeepSeekRejectsUnsupportedReadOnlyOptionBeforeLaunching(t *testing.T) {
	driver, _, trace := deepseekFixtureDriver(t, "")
	req := agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "keep my content", NoFileEditHint: true}
	err := driver.RunTurn(t.Context(), req, func(agentruntime.NormalizedStreamEvent) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "只读") {
		t.Fatalf("unsupported read-only mode returned %v", err)
	}
	if _, err := os.Stat(trace); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("SDK started despite unsupported read-only mode: %v", err)
	}
}

func TestDeepSeekResumeErrorNeverCreatesReplacementSession(t *testing.T) {
	driver, _, trace := deepseekFixtureDriver(t, "resume_error")
	var events []agentruntime.NormalizedStreamEvent
	err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "continue", ProviderSessionID: "fixed-session"}, func(event agentruntime.NormalizedStreamEvent) error { events = append(events, event); return nil })
	if err == nil || !strings.Contains(err.Error(), "SessionAlreadyOwnedError") {
		t.Fatalf("resume error = %v", err)
	}
	for _, frame := range deepseekReadRequests(t, trace) {
		if frame.Method == "session/prompt" {
			t.Fatal("failed resume silently created or prompted a replacement session")
		}
	}
	if len(events) != 1 || events[0].Type != agentruntime.Failed {
		t.Fatalf("failed resume falsely announced a session: %+v", events)
	}
}

func TestDeepSeekCancellationStopsTreeAndReleasesSession(t *testing.T) {
	driver, home, trace := deepseekFixtureDriver(t, "cancel")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var events []agentruntime.NormalizedStreamEvent
	var sessionID string
	err := driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "run"}, func(event agentruntime.NormalizedStreamEvent) error {
		events = append(events, event)
		if event.Type == agentruntime.SessionStarted {
			sessionID = event.ProviderSessionID
		}
		if event.Type == agentruntime.ToolStep && event.Name == "started-child" {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) || !cancellationLeavesOnly(err) {
		t.Fatalf("cancel = %v", err)
	}
	if len(events) == 0 || events[len(events)-1].Type != agentruntime.Cancelled {
		t.Fatalf("cancelled terminal missing: %+v", events)
	}
	deepseekAssertUnlocked(t, filepath.Join(home, "sessions", sessionID, "session.lock"))
	data, err := os.ReadFile(trace + ".pids")
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range strings.Fields(string(data)) {
		pid, err := strconv.Atoi(text)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("process %d remained after cancellation: %v", pid, err)
		}
	}
}

func TestDeepSeekRejectsInvalidStreamsAndUnfinishedTurns(t *testing.T) {
	for _, mode := range []string{"malformed", "wrong_id", "missing_terminal", "turn_error"} {
		t.Run(mode, func(t *testing.T) {
			driver, _, _ := deepseekFixtureDriver(t, mode)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var terminal agentruntime.NormalizedStreamEvent
			err := driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(event agentruntime.NormalizedStreamEvent) error { terminal = event; return nil })
			want := agentruntime.Failed
			if mode == "missing_terminal" {
				want = agentruntime.Unconfirmed
			}
			if err == nil || terminal.Type != want {
				t.Fatalf("%s falsely completed: %v %+v", mode, err, terminal)
			}
			if (mode == "malformed" || mode == "wrong_id") && (strings.Contains(err.Error(), "shutdown") || strings.Contains(err.Error(), "broken pipe")) {
				t.Fatalf("unusable protocol produced secondary shutdown noise: %v", err)
			}
		})
	}
}

func TestDeepSeekCatalogReportsInstalledAndMissingCLI(t *testing.T) {
	driver, home, _ := deepseekFixtureDriver(t, "")
	entry, err := driver.Describe(t.Context())
	if err != nil || !entry.Available || entry.AgentType != agentruntime.DeepSeekHarness || entry.Version != "dsh 0.2.2-rc.5" || entry.NativeStorageHint != filepath.Join(home, "sessions") {
		t.Fatalf("catalog = %+v, %v", entry, err)
	}
	driver, err = drivers.NewDeepSeekHarness(drivers.CommandConfig{Executable: filepath.Join(t.TempDir(), "missing-dsh")})
	if err != nil {
		t.Fatal(err)
	}
	entry, err = driver.Describe(t.Context())
	if err != nil || entry.Available || entry.Diagnostic == "" || !strings.Contains(entry.InstallHint, "@deepseek-ai/dsh") {
		t.Fatalf("missing CLI catalog = %+v, %v", entry, err)
	}
}

type deepseekRequest struct {
	Method string `json:"method"`
	Params struct {
		SessionID     string                  `json:"sessionId"`
		ContentBlocks []struct{ Text string } `json:"contentBlocks"`
	} `json:"params"`
}

func deepseekReadRequests(t *testing.T, path string) []deepseekRequest {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	}()
	var result []deepseekRequest
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		var frame deepseekRequest
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			t.Fatal(err)
		}
		result = append(result, frame)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return result
}

func deepseekAssertUnlocked(t *testing.T, path string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := file.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("native session still owned after turn: %v", err)
	}
}

func assertDeepseekNormalizedEvents(t *testing.T, events []agentruntime.NormalizedStreamEvent) {
	t.Helper()
	var text, usage, tool, mcp, skill bool
	for _, event := range events {
		if event.Type == agentruntime.TextDelta && event.Text == "answer" {
			text = true
		}
		if event.Type == agentruntime.RawUsage && event.UsageKind == "single_request" && strings.Contains(string(event.RawJSON), "inputTokens") {
			usage = true
		}
		if event.Type == agentruntime.ToolStep {
			switch event.CapabilityKind {
			case "tool":
				if len(event.TouchedFiles) == 1 && event.TouchedFiles[0] == "source.go" {
					tool = true
				}
			case "mcp":
				mcp = true
			case "skill":
				skill = true
			}
		}
	}
	if !text || !usage || !tool || !mcp || !skill {
		t.Fatalf("normalized events missing fields: text=%v usage=%v tool=%v mcp=%v skill=%v", text, usage, tool, mcp, skill)
	}
}
