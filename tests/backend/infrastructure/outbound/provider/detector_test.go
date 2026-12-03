package provider_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/agent"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/provider"
)

type capabilityAdapter struct{}

func (capabilityAdapter) Capabilities(providerType agent.Provider) (agent.Capabilities, error) {
	switch providerType {
	case agent.ProviderCodex:
		return agent.Capabilities{Start: true, Resume: true, Cancel: true, StreamEvents: true}, nil
	case agent.ProviderClaudeCode:
		return agent.Capabilities{Start: true, Resume: true, StreamEvents: true}, nil
	default:
		return agent.Capabilities{}, application.ErrInvalidArgument
	}
}

func TestCommandDetectorUsesFormalAdapterCapabilities(t *testing.T) {
	path := t.TempDir()
	t.Setenv("PATH", path)
	for _, command := range []string{"codex", "claude"} {
		if err := os.WriteFile(path+"/"+command, []byte("#!/bin/sh\nprintf '%s\\n' version-fixture\n"), 0o755); err != nil {
			t.Fatalf("write %s fixture: %v", command, err)
		}
	}
	results, err := (provider.CommandDetector{Adapter: capabilityAdapter{}, Timeout: 30 * time.Second}).Detect(context.Background(), []string{"codex", "claude"})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("results length = %d, want 2", len(results))
	}
	if !results[0].Detected || results[0].Capabilities != (agent.Capabilities{Start: true, Resume: true, Cancel: true, StreamEvents: true}) {
		t.Fatalf("codex detection = %#v", results[0])
	}
	if !results[1].Detected || results[1].Capabilities != (agent.Capabilities{Start: true, Resume: true, StreamEvents: true}) {
		t.Fatalf("claude detection = %#v", results[1])
	}
}

func TestCommandDetectorClearsCapabilitiesWhenCommandIsUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	results, err := (provider.CommandDetector{Adapter: capabilityAdapter{}}).Detect(context.Background(), []string{"codex"})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(results) != 1 || results[0].Detected || results[0].Capabilities != (agent.Capabilities{}) {
		t.Fatalf("unavailable detection = %#v", results)
	}
}

func TestCommandDetectorRejectsEmptyVersionOutput(t *testing.T) {
	path := t.TempDir()
	t.Setenv("PATH", path)
	if err := os.WriteFile(path+"/codex", []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write codex fixture: %v", err)
	}
	results, err := (provider.CommandDetector{Adapter: capabilityAdapter{}}).Detect(context.Background(), []string{"codex"})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(results) != 1 || results[0].Detected || results[0].Status != "offline" || results[0].Capabilities != (agent.Capabilities{}) {
		t.Fatalf("empty version detection = %#v", results)
	}
	if results[0].Error == nil || *results[0].Error != "version probe returned empty output" {
		t.Fatalf("empty version error = %#v", results[0].Error)
	}
}

func TestCommandDetectorUsesExplicitCommandPathBeforePATH(t *testing.T) {
	configuredDir := t.TempDir()
	configuredPath := filepath.Join(configuredDir, "codex")
	if err := os.WriteFile(configuredPath, []byte("#!/bin/sh\nprintf '%s\\n' configured-version\n"), 0o755); err != nil {
		t.Fatalf("write configured codex fixture: %v", err)
	}

	pathDir := t.TempDir()
	pathCommand := filepath.Join(pathDir, "codex")
	if err := os.WriteFile(pathCommand, []byte("#!/bin/sh\nprintf '%s\\n' path-version\n"), 0o755); err != nil {
		t.Fatalf("write PATH codex fixture: %v", err)
	}
	t.Setenv("PATH", pathDir)

	results, err := (provider.CommandDetector{
		Adapter:      capabilityAdapter{},
		CommandPaths: map[string]string{"codex": configuredPath},
	}).Detect(context.Background(), []string{"codex"})
	if err != nil {
		t.Fatalf("Detect: %v", err)
	}
	if len(results) != 1 || !results[0].Detected {
		t.Fatalf("configured detection = %#v", results)
	}
	if results[0].Command != configuredPath || results[0].Version != "configured-version" {
		t.Fatalf("configured result = %#v", results[0])
	}
}
