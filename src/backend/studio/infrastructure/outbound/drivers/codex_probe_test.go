//go:build !windows

package drivers

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestCodexRefreshRetriesOptionalProbeAndKeepsChatUsable(t *testing.T) {
	directory := t.TempDir()
	marker := filepath.Join(directory, "native-ready")
	executable := filepath.Join(directory, "codex")
	const cli = `#!/bin/sh
case "$1 $2" in
 "exec --help") echo --json ;;
 "resume --help") if [ ! -f "$MARKER" ]; then echo "fixture I/O failure" >&2; exit 42; fi; echo --remote ;;
 "app-server --help") echo --listen ;;
 "--version ") echo "codex-cli 1" ;;
 exec*) printf '%s\n' '{"type":"thread.started","thread_id":"sample"}' '{"type":"turn.completed"}' ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile(executable, []byte(cli), 0700); err != nil {
		t.Fatal(err)
	}
	reg, err := NewDiscoveredRegistry(t.Context(), CommandConfig{Environment: []string{"PATH=" + directory, "MARKER=" + marker}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := reg.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	entries, err := reg.Catalog(t.Context())
	if err != nil || len(entries) != 1 || !entries[0].Available || entries[0].NativeTUI || !strings.Contains(entries[0].Diagnostic, "fixture I/O failure") {
		t.Fatalf("first scan = %+v, %v", entries, err)
	}
	driver, err := reg.Lookup(agentruntime.Codex)
	if err != nil {
		t.Fatal(err)
	}
	done := false
	if err := driver.RunTurn(t.Context(), agentruntime.TurnRequest{WorkingDir: directory, Prompt: "read"}, func(e agentruntime.NormalizedStreamEvent) error {
		done = done || e.Type == agentruntime.Completed
		return nil
	}); err != nil || !done {
		t.Fatalf("structured chat after optional probe error = %v, done=%t", err, done)
	}
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	entries, err = reg.Refresh(t.Context())
	if err != nil || len(entries) != 1 || !entries[0].Available || !entries[0].NativeTUI || entries[0].Diagnostic != "" {
		t.Fatalf("retry did not recover the same installation: %+v, %v", entries, err)
	}
}

func TestCodexInheritsNativeServiceTierUnlessFastRequested(t *testing.T) {
	if args := codexModelArgs(agentruntime.TurnRequest{}); len(args) != 0 {
		t.Fatalf("unexpected CLI overrides: %v", args)
	}
	if args := codexModelArgs(agentruntime.TurnRequest{FastMode: true}); !slices.Equal(args, []string{"-c", `service_tier="fast"`}) {
		t.Fatalf("explicit fast: %v", args)
	}
}
