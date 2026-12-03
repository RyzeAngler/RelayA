package agentconfig_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/application"
	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/infrastructure/outbound/agentconfig"
)

func ptr(value string) *string { return &value }
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAgentConfigurationMergeResetAndRestartPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "studio-data", "agent-config.json")
	store, err := agentconfig.NewFileStore(path)
	must(t, err)
	initial, err := store.Get(t.Context(), agentruntime.Codex)
	must(t, err)
	if initial.AgentType != agentruntime.Codex || initial.Executable != "" || initial.Model != "" {
		t.Fatalf("initial = %+v", initial)
	}
	executable := filepath.Join(t.TempDir(), "not-yet-installed-codex")
	saved, err := store.Patch(t.Context(), agentruntime.Codex, application.AgentConfigurationPatch{Executable: &executable, Model: ptr("initial-model")})
	must(t, err)
	updated, err := store.Patch(t.Context(), agentruntime.Codex, application.AgentConfigurationPatch{Model: ptr("new-model")})
	must(t, err)
	if updated.Executable != saved.Executable || updated.Model != "new-model" {
		t.Fatalf("partial update discarded configuration: %+v", updated)
	}
	info, err := os.Stat(path)
	must(t, err)
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("configuration permissions = %o", info.Mode().Perm())
	}
	restarted, err := agentconfig.NewFileStore(path)
	must(t, err)
	loaded, err := restarted.Get(t.Context(), agentruntime.Codex)
	must(t, err)
	if !reflect.DeepEqual(updated, loaded) {
		t.Fatalf("restart lost configuration: %+v != %+v", updated, loaded)
	}
	reset, err := restarted.Patch(t.Context(), agentruntime.Codex, application.AgentConfigurationPatch{Executable: ptr(""), Model: ptr("")})
	must(t, err)
	if reset.Executable != "" || reset.Model != "" {
		t.Fatalf("native defaults not restored: %+v", reset)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	must(t, err)
	if len(files) != 1 || files[0].Name() != "agent-config.json" {
		t.Fatalf("atomic temporary files leaked: %+v", files)
	}
}

func TestAgentConfigurationRejectsRelativePathAndInvalidAgentWithoutMutation(t *testing.T) {
	store, err := agentconfig.NewFileStore(filepath.Join(t.TempDir(), "agent-config.json"))
	must(t, err)
	for _, value := range []string{"codex", "./bin/codex", "../codex", "~/bin/codex", "/tmp/codex\x00"} {
		_, err := store.Patch(t.Context(), agentruntime.Codex, application.AgentConfigurationPatch{Executable: &value})
		if !errors.Is(err, application.ErrInvalidAgentConfiguration) {
			t.Fatalf("accepted invalid executable %q: %v", value, err)
		}
	}
	_, err = store.Patch(t.Context(), agentruntime.Codex, application.AgentConfigurationPatch{Model: ptr("model\nflag")})
	if !errors.Is(err, application.ErrInvalidAgentConfiguration) {
		t.Fatalf("accepted invalid model: %v", err)
	}
	_, err = store.Get(t.Context(), "unknown-agent")
	if !errors.Is(err, application.ErrInvalidAgentConfiguration) {
		t.Fatalf("accepted unknown agent: %v", err)
	}
	got, err := store.Get(t.Context(), agentruntime.Codex)
	must(t, err)
	if got.Executable != "" || got.Model != "" {
		t.Fatalf("validation failure mutated configuration: %+v", got)
	}
}

func TestAgentConfigurationWriteFailureAndCancellationPreserveMemoryAndDisk(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "studio-data")
	path := filepath.Join(directory, "agent-config.json")
	store, err := agentconfig.NewFileStore(path)
	must(t, err)
	original, err := store.Patch(t.Context(), agentruntime.Codex, application.AgentConfigurationPatch{Model: ptr("saved-model")})
	must(t, err)
	backup := filepath.Join(root, "backup")
	must(t, os.Rename(directory, backup))
	must(t, os.WriteFile(directory, []byte("not a directory"), 0o600))
	_, err = store.Patch(t.Context(), agentruntime.Codex, application.AgentConfigurationPatch{Model: ptr("must-not-publish")})
	if err == nil {
		t.Fatal("configuration write unexpectedly succeeded")
	}
	after, err := store.Get(t.Context(), agentruntime.Codex)
	must(t, err)
	if after != original {
		t.Fatalf("failed persistence changed memory: %+v", after)
	}
	must(t, os.Remove(directory))
	must(t, os.Rename(backup, directory))
	restarted, err := agentconfig.NewFileStore(path)
	must(t, err)
	persisted, err := restarted.Get(t.Context(), agentruntime.Codex)
	must(t, err)
	if persisted != original {
		t.Fatalf("failed persistence changed disk: %+v", persisted)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = store.Patch(ctx, agentruntime.Codex, application.AgentConfigurationPatch{Model: ptr("cancelled")})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled update = %v", err)
	}
	after, err = store.Get(t.Context(), agentruntime.Codex)
	must(t, err)
	if after != original {
		t.Fatal("cancelled update changed memory")
	}
}

func TestAgentConfigurationStrictFileValidation(t *testing.T) {
	for _, input := range []string{`not JSON`, `{}`, `{"agents":null}`, `{"agents":[],"credentials":{}}`, `{"agents":[]} {}`, `{"agents":[{"agent_type":"codex","executable":"relative"}]}`, `{"agents":[{"agent_type":"codex"},{"agent_type":"codex"}]}`} {
		t.Run(input, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "agent-config.json")
			must(t, os.WriteFile(path, []byte(input), 0o600))
			if _, err := agentconfig.NewFileStore(path); err == nil {
				t.Fatalf("accepted invalid current file: %s", input)
			}
		})
	}
}

func TestAgentConfigurationConcurrentPatchesDoNotLoseOtherAgents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent-config.json")
	store, err := agentconfig.NewFileStore(path)
	must(t, err)
	var group sync.WaitGroup
	kinds := agentruntime.AgentTypes()
	results := make(chan error, len(kinds))
	for _, kind := range kinds {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := store.Patch(t.Context(), kind, application.AgentConfigurationPatch{Model: ptr(string(kind) + "-model")})
			results <- err
		}()
	}
	group.Wait()
	close(results)
	for err := range results {
		must(t, err)
	}
	data, err := os.ReadFile(path)
	must(t, err)
	var document struct {
		Agents []application.AgentConfiguration `json:"agents"`
	}
	must(t, json.Unmarshal(data, &document))
	if len(document.Agents) != len(kinds) {
		t.Fatalf("configuration dropped agents: %+v", document)
	}
	for _, value := range document.Agents {
		if value.Model != string(value.AgentType)+"-model" {
			t.Fatalf("concurrent patch was lost: %+v", value)
		}
	}
}
