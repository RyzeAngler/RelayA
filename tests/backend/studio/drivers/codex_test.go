package drivers_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

func fixtureConfig(t *testing.T, provider, mode string) (drivers.CommandConfig, string) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	log := filepath.Join(root, "invocations.jsonl")
	return drivers.CommandConfig{
		Executable: executable,
		Environment: append(os.Environ(),
			"SUXUAN_DRIVER_FIXTURE=1", "SUXUAN_FIXTURE_PROVIDER="+provider,
			"SUXUAN_FIXTURE_MODE="+mode, "SUXUAN_FIXTURE_LOG="+log,
			"SUXUAN_FIXTURE_PIDS="+filepath.Join(root, "fixture-pids"),
			"CODEX_HOME="+filepath.Join(root, "native-codex"), "DSH_HOME="+filepath.Join(root, "native-dsh")),
		ThreadSource: "suxuan-studio",
	}, log
}

func fixtureDriver(t *testing.T, provider, mode string) (application.StudioDriver, string) {
	t.Helper()
	config, log := fixtureConfig(t, provider, mode)
	var driver application.StudioDriver
	var err error
	if provider == "codex" {
		driver, err = drivers.NewCodex(config)
	} else {
		driver, err = drivers.NewAntigravity(config)
	}
	if err != nil {
		t.Fatal(err)
	}
	return driver, log
}

func readInvocations(t *testing.T, log string) []invocationRecord {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var records []invocationRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var record invocationRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	return records
}

func hasArgs(args []string, sequence ...string) bool {
	return strings.Contains("\x00"+strings.Join(args, "\x00")+"\x00", "\x00"+strings.Join(sequence, "\x00")+"\x00")
}

func TestCodexThreeTurnsPreserveNativeSessionAndInput(t *testing.T) {
	t.Parallel()
	driver, log := fixtureDriver(t, "codex", "success")
	request := agentruntime.TurnRequest{RoomAgentID: "room-agent-1", WorkingDir: t.TempDir(), Prompt: "  @真实引用\n\tprivate stdin prompt\r\nsecond line  \n", NoFileEditHint: true, Model: "test-model"}
	for range 3 {
		events := runSuccessfulTurn(t, driver, request)
		request.ProviderSessionID = events[0].ProviderSessionID
		if request.ProviderSessionID != "fixed-native-session" {
			t.Fatalf("session ID = %q", request.ProviderSessionID)
		}
		if !strings.HasSuffix(events[0].NativeStorageHint, filepath.Join("native-codex", "sessions")) {
			t.Fatalf("native home was not preserved: %s", events[0].NativeStorageHint)
		}
	}
	records := readInvocations(t, log)
	if len(records) != 3 {
		t.Fatalf("native invocation count = %d, want 3", len(records))
	}
	for i, record := range records {
		if record.Input != request.Prompt || hasArgs(record.Args, request.Prompt) || hasArgs(record.Args, "--ephemeral") {
			t.Fatalf("prompt or storage contract violated: %+v", record)
		}
		if !hasArgs(record.Args, "--model", "test-model") || !hasArgs(record.Args, "--thread-source", "suxuan-studio") {
			t.Fatalf("explicit execution options missing: %v", record.Args)
		}
		if i == 0 {
			if hasArgs(record.Args, "resume") || !hasArgs(record.Args, "-s", "read-only") || !hasArgs(record.Args, "-C", request.WorkingDir) {
				t.Fatalf("first invocation = %v", record.Args)
			}
		} else if !hasArgs(record.Args, "exec", "resume") || !hasArgs(record.Args, "-c", `sandbox_mode="read-only"`) || !hasArgs(record.Args, "fixed-native-session", "-") {
			t.Fatalf("resume invocation = %v", record.Args)
		}
		if record.CodexHome == "" || record.DSHHome == "" {
			t.Fatalf("native configuration environment was lost: %+v", record)
		}
	}
}

func runSuccessfulTurn(t *testing.T, driver application.StudioDriver, request agentruntime.TurnRequest) []agentruntime.NormalizedStreamEvent {
	t.Helper()
	var events []agentruntime.NormalizedStreamEvent
	err := driver.RunTurn(t.Context(), request, func(event agentruntime.NormalizedStreamEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 3 || events[0].Type != agentruntime.SessionStarted || events[len(events)-1].Type != agentruntime.Completed {
		t.Fatalf("incomplete event sequence: %+v", events)
	}
	var text strings.Builder
	capabilities := make(map[string]bool)
	var usage, fileChange bool
	for _, event := range events {
		text.WriteString(event.Text)
		if event.CapabilityKind != "" {
			capabilities[event.CapabilityKind] = true
		}
		usage = usage || event.Type == agentruntime.RawUsage && len(event.RawJSON) > 0
		fileChange = fileChange || len(event.TouchedFiles) == 1 && event.TouchedFiles[0] == "src/change.go"
	}
	if text.String() != "hello world" || !usage || !fileChange || !capabilities["tool"] || !capabilities["mcp"] || !capabilities["skill"] {
		t.Fatalf("normalized stream lost text, usage, capability or edits: %+v", events)
	}
	return events
}

func TestStreamDriversRejectBrokenTurnsWithoutCompleted(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"codex", "antigravity"} {
		for _, mode := range []string{"drift", "missing_session", "missing_terminal", "failed", "invalid_json", "nonzero"} {
			t.Run(provider+"/"+mode, func(t *testing.T) {
				t.Parallel()
				driver, _ := fixtureDriver(t, provider, mode)
				request := agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "test", ProviderSessionID: "fixed-native-session"}
				var events []agentruntime.NormalizedStreamEvent
				err := driver.RunTurn(t.Context(), request, func(event agentruntime.NormalizedStreamEvent) error { events = append(events, event); return nil })
				if err == nil {
					t.Fatal("broken native stream was accepted")
				}
				for _, event := range events {
					if event.Type == agentruntime.Completed {
						t.Fatalf("false completion published: %+v", event)
					}
				}
				want := agentruntime.Failed
				if mode == "missing_terminal" || mode == "missing_session" || mode == "nonzero" {
					want = agentruntime.Unconfirmed
				}
				if events[len(events)-1].Type != want {
					t.Fatalf("final event = %+v", events[len(events)-1])
				}
			})
		}
	}
}

func TestStreamDriverPreservesConsumerFailure(t *testing.T) {
	t.Parallel()
	driver, _ := fixtureDriver(t, "codex", "success")
	want := errors.New("subscriber unavailable")
	err := driver.RunTurn(context.Background(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "test"}, func(event agentruntime.NormalizedStreamEvent) error {
		if event.Type == agentruntime.ToolStep {
			return want
		}
		return nil
	})
	if !errors.Is(err, want) {
		t.Fatalf("consumer error lost: %v", err)
	}
}
