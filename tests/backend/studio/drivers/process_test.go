package drivers_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/pkg/proctree"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

func TestAntigravityDeniedActionEndsTurnCleanly(t *testing.T) {
	for _, mode := range []string{"denied_action", "denied_action_hang"} {
		t.Run(mode, func(t *testing.T) {
			config, _ := fixtureConfig(t, "antigravity", mode)
			config.Environment = append(config.Environment, "GORACE=atexit_sleep_ms=0")
			driver, err := drivers.NewAntigravity(config)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			var last agentruntime.NormalizedStreamEvent
			err = driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "review", NoFileEditHint: true}, func(e agentruntime.NormalizedStreamEvent) error {
				last = e
				return nil
			})
			if ctx.Err() != nil || err == nil || !strings.Contains(err.Error(), "Bash 操作被拒绝") || last.Type != agentruntime.Failed {
				t.Fatalf("denial result = %v, event = %v", err, last.Type)
			}
			if mode == "denied_action" && (strings.Contains(err.Error(), "studio driver exited") || strings.Contains(err.Error(), "permission setup advice")) {
				t.Fatalf("spurious exit diagnostic: %v", err)
			}
		})
	}
}

func TestCodexCancellationWaitsForEntireProcessTree(t *testing.T) {
	t.Parallel()
	config, _ := fixtureConfig(t, "codex", "cancel")
	pidsFile := filepath.Join(t.TempDir(), "pids")
	config.Environment = append(config.Environment, "SUXUAN_FIXTURE_PIDS="+pidsFile)
	driver, err := drivers.NewCodex(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var events []agentruntime.NormalizedStreamEvent
	err = driver.RunTurn(ctx, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "cancel fixture"}, func(event agentruntime.NormalizedStreamEvent) error {
		events = append(events, event)
		if event.Type == agentruntime.SessionStarted {
			cancel()
		}
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
	if events[len(events)-1].Type != agentruntime.Cancelled {
		t.Fatalf("last event = %+v", events[len(events)-1])
	}
	data, err := os.ReadFile(pidsFile)
	if err != nil {
		t.Fatal(err)
	}
	var parentPID, childPID int
	if _, err := fmt.Sscanf(string(data), "%d %d", &parentPID, &childPID); err != nil {
		t.Fatal(err)
	}
	for _, pid := range []int{parentPID, childPID} {
		alive, err := proctree.Alive(pid)
		if err != nil || alive {
			t.Fatalf("RunTurn returned with PID %d still present: alive=%v err=%v", pid, alive, err)
		}
	}
}

func TestCodexEmptyEnvironmentInheritsNativeConfiguration(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	log := filepath.Join(root, "invocations")
	t.Setenv("SUXUAN_DRIVER_FIXTURE", "1")
	t.Setenv("SUXUAN_FIXTURE_PROVIDER", "codex")
	t.Setenv("SUXUAN_FIXTURE_LOG", log)
	t.Setenv("CODEX_HOME", filepath.Join(root, "existing-native-home"))
	driver, err := drivers.NewCodex(drivers.CommandConfig{Executable: executable})
	if err != nil {
		t.Fatal(err)
	}
	runSuccessfulTurn(t, driver, agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "inherit home"})
	record := readInvocations(t, log)[0]
	if record.CodexHome != os.Getenv("CODEX_HOME") {
		t.Fatalf("native CODEX_HOME overwritten: %q", record.CodexHome)
	}
}

func TestDriverValidationRejectsBeforeSpawning(t *testing.T) {
	t.Parallel()
	request := agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "test"}
	for _, test := range []struct {
		name   string
		change func(*agentruntime.TurnRequest)
	}{
		{"empty prompt", func(r *agentruntime.TurnRequest) { r.Prompt = " " }},
		{"relative directory", func(r *agentruntime.TurnRequest) { r.WorkingDir = "relative" }},
		{"option-shaped session", func(r *agentruntime.TurnRequest) { r.ProviderSessionID = "--latest" }},
		{"option-shaped model", func(r *agentruntime.TurnRequest) { r.Model = "--dangerous-option" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			driver, log := fixtureDriver(t, "codex", "success")
			invalid := request
			test.change(&invalid)
			if err := driver.RunTurn(t.Context(), invalid, func(agentruntime.NormalizedStreamEvent) error { return nil }); err == nil {
				t.Fatal("invalid request accepted")
			}
			if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("invalid request spawned CLI: %v", err)
			}
		})
	}
}

func TestDriverChildrenCannotInheritManagementTokens(t *testing.T) {
	for _, kind := range []string{"codex", "antigravity"} {
		t.Run(kind, func(t *testing.T) {
			config, log := fixtureConfig(t, kind, "success")
			config.Environment = append(config.Environment, "SUXUAN_API_TOKEN=fixture-hub-token", "SUXUAN_STUDIO_API_TOKEN=fixture-studio-token")
			var driver interface {
				RunTurn(context.Context, agentruntime.TurnRequest, func(agentruntime.NormalizedStreamEvent) error) error
			}
			var err error
			if kind == "codex" {
				driver, err = drivers.NewCodex(config)
			} else {
				driver, err = drivers.NewAntigravity(config)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: t.TempDir(), Prompt: "answer"}, func(agentruntime.NormalizedStreamEvent) error { return nil }); err != nil {
				t.Fatal(err)
			}
			record := readInvocations(t, log)[0]
			if record.HubToken != "" || record.StudioToken != "" {
				t.Fatal("management token inherited by native CLI")
			}
		})
	}
}
