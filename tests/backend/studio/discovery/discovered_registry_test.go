package discovery_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/drivers"
)

// A real short-lived subprocess fixture records CLI arguments, without reading
// credentials, accessing native homes, or performing a model request.
func init() {
	if os.Getenv("SUXUAN_AGENT_CONFIGURATION_FIXTURE") != "1" {
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("agent-config-fixture 1.0")
		os.Exit(0)
	}
	if modelFile := os.Getenv("SUXUAN_TEST_AGY_MODELS"); modelFile != "" && len(os.Args) == 2 {
		switch os.Args[1] {
		case "--help":
			fmt.Println("--input-format --output-format")
			os.Exit(0)
		case "models":
			models, err := os.ReadFile(modelFile)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Print(string(models))
			os.Exit(0)
		}
	}
	if len(os.Args) > 1 && os.Args[len(os.Args)-1] == "--help" {
		switch {
		case len(os.Args) == 3 && os.Args[1] == "exec":
			fmt.Println("--json")
		case strings.Contains(filepath.Base(os.Args[0]), "claude"):
			fmt.Fprintln(os.Stderr, "--print --verbose --output-format stream-json --resume --permission-mode --model")
		default:
			fmt.Println("unsupported help")
		}
		os.Exit(0)
	}
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	data, err := json.Marshal(os.Args[1:])
	if err == nil {
		err = os.WriteFile(os.Getenv("SUXUAN_AGENT_CONFIGURATION_TRACE"), data, 0o600)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if strings.Contains(filepath.Base(os.Args[0]), "claude") {
		fmt.Println(`{"type":"system","subtype":"init","session_id":"claude-session"}`)
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"text","text":"fixture answer"},{"type":"tool_use","name":"Read"}]}}`)
		fmt.Println(`{"type":"result","subtype":"success","is_error":false,"result":"fixture answer","session_id":"claude-session","usage":{"input_tokens":3,"output_tokens":2}}`)
		os.Exit(0)
	}
	fmt.Println(`{"type":"thread.started","thread_id":"configured-session"}`)
	fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"answer"}}`)
	fmt.Println(`{"type":"turn.completed"}`)
	os.Exit(0)
}

// Install a copy of the test executable under the CLI's discovered command
// name. The fixture's --help describes only the protocol under test.
func installCLI(t *testing.T, dir, name string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	self, err := os.Executable()
	must(t, err)
	source, err := os.Open(self)
	must(t, err)
	defer source.Close()
	target, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	must(t, err)
	_, err = io.Copy(target, source)
	must(t, err)
	must(t, target.Close())
	return path
}

func TestModelDiscoveryRetriesFailedProbeAndReturnsCatalogWithoutDefault(t *testing.T) {
	dir := t.TempDir()
	installCLI(t, dir, "agy")
	modelFile := filepath.Join(dir, "models.tsv")
	env := []string{"PATH=" + dir, "SUXUAN_AGENT_CONFIGURATION_FIXTURE=1", "SUXUAN_TEST_AGY_MODELS=" + modelFile}
	registry, err := drivers.NewDiscoveredRegistry(t.Context(), drivers.CommandConfig{Environment: env})
	must(t, err)
	catalog, err := registry.Models(t.Context(), agentruntime.Antigravity, false)
	must(t, err)
	if !catalog.ProbeFailed || catalog.Diagnostic == "" {
		t.Fatalf("model probe did not report failure: %+v", catalog)
	}
	must(t, os.WriteFile(modelFile, []byte("local-model\tLocal Model\n"), 0600))
	catalog, err = registry.Models(t.Context(), agentruntime.Antigravity, false)
	must(t, err)
	if catalog.ProbeFailed || catalog.Diagnostic != "" || catalog.DefaultModel != "" || len(catalog.Models) != 1 || catalog.Models[0].ID != "local-model" {
		t.Fatalf("unexpected recovered model catalog: %+v", catalog)
	}
}

func TestDiscoveredModelOverridesUseLocalCLIAndLastAdvertisedModel(t *testing.T) {
	dir := t.TempDir()
	installCLI(t, dir, "agy")
	modelFile := filepath.Join(dir, "models.tsv")
	env := []string{"PATH=" + dir, "SUXUAN_AGENT_CONFIGURATION_FIXTURE=1", "SUXUAN_TEST_AGY_MODELS=" + modelFile}
	registry, err := drivers.NewDiscoveredRegistry(t.Context(), drivers.CommandConfig{Environment: env})
	must(t, err)
	driver, err := registry.Lookup(agentruntime.Antigravity)
	must(t, err)
	provider := driver.(application.ModelSettingsProvider)
	contract, err := provider.ModelSettingsCatalog(t.Context())
	must(t, err)
	if !contract.CustomAllowed || !slices.Contains(contract.ReasoningEfforts, "high") || contract.SupportsFastMode {
		t.Fatalf("offline CLI override contract: %+v", contract)
	}
	must(t, os.WriteFile(modelFile, []byte("local-low\tLocal model\n"), 0600))
	live, err := registry.Models(t.Context(), agentruntime.Antigravity, true)
	must(t, err)
	if live.ProbeFailed {
		t.Fatalf("fixture listing failed: %s", live.Diagnostic)
	}
	must(t, os.Remove(modelFile))
	contract, err = provider.ModelSettingsCatalog(t.Context())
	must(t, err)
	if !contract.CustomAllowed || len(contract.Models) != 1 || contract.Models[0].ID != "local-low" || !slices.Equal(contract.Models[0].ReasoningEfforts, []string{"low"}) || !slices.Contains(contract.ReasoningEfforts, "high") {
		t.Fatalf("advertised model and independent custom-model capabilities: %+v", contract)
	}
}

func TestStartupDiscoveryAndRefreshBindOnlyInstalledChatDrivers(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	env := []string{"PATH=" + strings.Join([]string{first, second, first}, string(os.PathListSeparator)), "SUXUAN_ADAPTER_CODEX_PATH=" + filepath.Join(first, "obsolete-override"), "SUXUAN_AGENT_CONFIGURATION_FIXTURE=1"}
	registry, err := drivers.NewDiscoveredRegistry(t.Context(), drivers.CommandConfig{Environment: env})
	must(t, err)
	entries, err := registry.Catalog(t.Context())
	must(t, err)
	if entries == nil || len(entries) != 0 {
		t.Fatalf("clean service should start with an empty catalog: %+v", entries)
	}
	codex := installCLI(t, first, "codex")
	other := installCLI(t, second, "codex")
	installCLI(t, first, "claude")
	installCLI(t, first, "agy")
	entries, err = registry.Refresh(t.Context())
	must(t, err)
	if len(entries) != 3 {
		t.Fatalf("unexpected inventory: %+v", entries)
	}
	for _, entry := range entries {
		switch entry.AgentType {
		case agentruntime.Codex:
			if !entry.Available || entry.Executable != codex {
				t.Fatalf("active PATH resolution: %+v", entry)
			}
		case agentruntime.Antigravity:
			if entry.Available || entry.Diagnostic == "" {
				t.Fatalf("incompatible protocol: %+v", entry)
			}
		case "claude":
			if !entry.Available || !entry.HubAvailable || entry.NativeTUI {
				t.Fatalf("Claude Studio and Hub capability: %+v", entry)
			}
		}
	}
	if _, err = registry.Lookup("claude"); err != nil {
		t.Fatal(err)
	}
	must(t, os.Remove(codex))
	if _, err = registry.Lookup(agentruntime.Codex); err == nil {
		t.Fatal("lookup silently switched to second executable")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = registry.Refresh(cancelled)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	entries, err = registry.Catalog(t.Context())
	must(t, err)
	if entries[0].Executable != codex {
		t.Fatal("failed refresh replaced the last complete snapshot")
	}
	entries, err = registry.Refresh(t.Context())
	must(t, err)
	if entries[0].Executable != other {
		t.Fatal("rescan failed to activate remaining installation")
	}
}

func TestDiscoveredTurnUsesNativeModelUnlessRoomSelectsAnOverride(t *testing.T) {
	dir := t.TempDir()
	installCLI(t, dir, "codex")
	trace := filepath.Join(dir, "trace.json")
	env := []string{"PATH=" + dir, "SUXUAN_AGENT_CONFIGURATION_FIXTURE=1", "SUXUAN_AGENT_CONFIGURATION_TRACE=" + trace}
	registry, err := drivers.NewDiscoveredRegistry(t.Context(), drivers.CommandConfig{Environment: env, ThreadSource: "vscode"})
	must(t, err)
	driver, err := registry.Lookup(agentruntime.Codex)
	must(t, err)
	for _, model := range []string{"", "room-specific-model"} {
		must(t, driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: dir, Prompt: "fixture only", Model: model}, func(agentruntime.NormalizedStreamEvent) error { return nil }))
		data, err := os.ReadFile(trace)
		must(t, err)
		var args []string
		must(t, json.Unmarshal(data, &args))
		if argumentValue(args, "--model") != model || argumentValue(args, "--thread-source") != "vscode" {
			t.Fatalf("unexpected execution arguments: %v", args)
		}
	}
}

func argumentValue(args []string, flag string) string {
	for i, argument := range args {
		if argument == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func TestClaudeStructuredTurnAndResume(t *testing.T) {
	dir := t.TempDir()
	trace := filepath.Join(dir, "invocation.json")
	exe := installCLI(t, dir, "claude")
	driver, err := drivers.NewClaude(drivers.CommandConfig{Executable: exe, Environment: []string{"SUXUAN_AGENT_CONFIGURATION_FIXTURE=1", "SUXUAN_AGENT_CONFIGURATION_TRACE=" + trace}})
	must(t, err)
	for _, session := range []string{"", "claude-session"} {
		var events []agentruntime.EventType
		must(t, driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: dir, Prompt: "example prompt", Model: "fixture-model", NoFileEditHint: true, ProviderSessionID: session}, func(event agentruntime.NormalizedStreamEvent) error {
			if event.ProviderSessionID != "claude-session" {
				t.Fatal(event)
			}
			events = append(events, event.Type)
			return nil
		}))
		if !slices.Equal(events, []agentruntime.EventType{agentruntime.SessionStarted, agentruntime.TextDelta, agentruntime.ToolStep, agentruntime.RawUsage, agentruntime.Completed}) {
			t.Fatal(events)
		}
		data, err := os.ReadFile(trace)
		must(t, err)
		var args []string
		must(t, json.Unmarshal(data, &args))
		if argumentValue(args, "--resume") != session || argumentValue(args, "--model") != "fixture-model" || argumentValue(args, "--permission-mode") != "plan" || argumentValue(args, "--output-format") != "stream-json" || !slices.Contains(args, "--verbose") {
			t.Fatal(args)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
