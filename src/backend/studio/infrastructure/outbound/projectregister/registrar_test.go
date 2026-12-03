package projectregister

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestTrustEditsPreserveUnrelatedBytes(t *testing.T) {
	const header = "['projects'.'/plain'] # note\r\n"
	const before = "# user config\r\nmodel = 'example'\r\n"
	const after = "[mcp_servers.example]\r\ncommand = 'local-tool' # keep\r\n"
	for _, test := range []struct{ name, original, target, expected string }{
		{"explicit", before + header + "trust_level = 'untrusted' # reason\r\n" + after, "/plain", before + header + "trust_level = \"trusted\" # reason\r\n" + after},
		{"omitted", before + header + after, "/plain", before + header + "trust_level = \"trusted\"\r\n" + after},
		{"idempotent", header + "trust_level = 'trusted'", "/plain", ""},
		{"inline", `projects = { '/plain' = { private = true } }`, "/plain", `projects = { '/plain' = {trust_level = "trusted",  private = true } }`},
		{"dotted", `projects.'/plain'.private = true`, "/plain", "projects.\"/plain\".trust_level = \"trusted\"\nprojects.'/plain'.private = true"},
		{"escaped", "# retain", "/dir/引号\"\\", "# retain\n\n[projects.\"/dir/引号\\\"\\\\\"]\ntrust_level = \"trusted\"\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := upsertTrust([]byte(test.original), test.target)
			if err != nil || string(got) != test.expected {
				t.Fatalf("edit = %q, %v; want %q", got, err, test.expected)
			}
		})
	}
}

func TestRegistrarKeepsInvalidOrReadOnlyConfigAndReportsCwdOnly(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	path := filepath.Join(home, "config.toml")
	registrar := New()
	for _, test := range []struct {
		content string
		mode    os.FileMode
	}{{"model = [broken", 0o600}, {"model = 'example'", 0o400}} {
		if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, test.mode); err != nil {
			t.Fatal(err)
		}
		if _, err := registrar.EnsureProject(t.Context(), agentruntime.Codex, root); err == nil {
			t.Fatal("invalid or read-only config was accepted")
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != test.content {
			t.Fatalf("changed original: %q, %v", data, err)
		}
	}
	for _, kind := range []agentruntime.AgentType{agentruntime.Antigravity, agentruntime.DeepSeekHarness} {
		result, err := registrar.EnsureProject(t.Context(), kind, root)
		if err != nil || result.Status != "cwd_only" || result.Target != "" {
			t.Fatalf("%s: %+v, %v", kind, result, err)
		}
		if _, err := registrar.EnsureProject(t.Context(), kind, filepath.Join(root, "missing")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("missing directory: %v", err)
		}
	}
}
