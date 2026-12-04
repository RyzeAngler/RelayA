package adapters_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type inventory struct {
	Agents      []map[string]json.RawMessage
	Dirs        []string `json:"adapter_dirs"`
	Diagnostics []string
}

func TestUnavailableProbeRetainsOnlyAnExecutableInstallation(t *testing.T) {
	lab := newLab(t)
	for _, id := range []string{"non-executable", "unsupported-executable"} {
		install(t, lab.root, id, id, "1.0.0")
	}
	inv := catalog(t, lab.start(t), false)
	for _, id := range []string{"non-executable", "unsupported-executable"} {
		row := entry(t, inv, id)
		got := field[string](t, row, "executable")
		if field[bool](t, row, "available") || field[string](t, row, "diagnostic") != "unsupported CLI" || (got != "") != (id == "unsupported-executable") {
			t.Errorf("%s: unexpected installation evidence: %+v", id, row)
		}
	}
}

func catalog(t *testing.T, server *daemon, refresh bool) inventory {
	t.Helper()
	method, path := "GET", "/agents/catalog"
	if refresh {
		method, path = "POST", path+"/refresh"
	}
	result := api[inventory](t, server, method, path, nil, 200)
	if result.Agents == nil || result.Dirs == nil {
		t.Fatal("missing agents/adapter_dirs arrays")
	}
	return result
}
func field[T any](t *testing.T, row map[string]json.RawMessage, key string) T {
	t.Helper()
	raw := row[key]
	if len(raw) == 0 || string(raw) == "null" {
		t.Fatalf("missing catalog field %q", key)
	}
	var value T
	check(t, json.Unmarshal(raw, &value))
	return value
}
func entries(t *testing.T, inv inventory, id string) []map[string]json.RawMessage {
	t.Helper()
	var rows []map[string]json.RawMessage
	for _, row := range inv.Agents {
		if field[string](t, row, "agent_type") == id {
			rows = append(rows, row)
		}
	}
	return rows
}
func entry(t *testing.T, inv inventory, id string) map[string]json.RawMessage {
	t.Helper()
	rows := entries(t, inv, id)
	if len(rows) != 1 {
		t.Fatalf("want one %q, got %d", id, len(rows))
	}
	return rows[0]
}
func checkCatalog(t *testing.T, inv inventory, path, id string) {
	t.Helper()
	spec := readSpec(t, path)
	row := entry(t, inv, id)
	for _, key := range []string{"display_name", "plugin_path", "plugin_version", "protocol", "executable", "version", "native_storage_hint", "visibility_boundary", "diagnostic"} {
		_ = field[string](t, row, key)
	}
	for _, key := range []string{"native_tui", "hub_available", "available"} {
		_ = field[bool](t, row, key)
	}
	source := field[string](t, row, "source")
	for _, key := range []string{"studio_chat", "native_tui", "hub_task", "project_register", "list_models"} {
		if _, ok := field[map[string]bool](t, row, "capabilities")[key]; !ok {
			t.Fatalf("missing capability %s", key)
		}
	}
	actual := field[string](t, row, "plugin_path")
	relative, err := filepath.Rel(path, actual)
	if err != nil || !filepath.IsLocal(relative) || !slices.Contains(inv.Dirs, filepath.Dir(path)) || source != "env" || !field[bool](t, row, "available") || field[string](t, row, "display_name") != spec.Display || field[string](t, row, "plugin_version") != spec.Version || field[string](t, row, "protocol") != protocol || !reflect.DeepEqual(field[map[string]bool](t, row, "capabilities"), spec.Capabilities) {
		t.Fatalf("incorrect metadata for %s (source=%s path=%s)", id, source, actual)
	}
}
func hasDiagnostic(lines []string, path string) bool {
	base := filepath.Base(path)
	for _, line := range lines {
		if strings.Contains(line, path+string(filepath.Separator)) {
			return true
		}
		tokens := strings.FieldsFunc(line, func(char rune) bool {
			return !(char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '-' || char == '_')
		})
		if slices.Contains(tokens, base) {
			return true
		}
	}
	return false
}
func rejected(t *testing.T, inv inventory, path, id string) {
	t.Helper()
	if !hasDiagnostic(inv.Diagnostics, path) {
		t.Fatalf("no separate data.diagnostics entry naming %s: %.800v", path, inv.Diagnostics)
	}
	if len(entries(t, inv, id)) != 0 {
		t.Fatalf("rejected %q exposed as a catalog item", id)
	}
	notProbed(t, path)
}
func notProbed(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(path, "observed-probe.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid candidate was probed, or unreadable marker: %s (%v)", path, err)
	}
}
func rewrite(t *testing.T, path string, change func(obj)) {
	t.Helper()
	var value obj
	check(t, json.Unmarshal(file(t, filepath.Join(path, manifestFile)), &value))
	change(value)
	put(t, filepath.Join(path, manifestFile), encode(t, value), 0600)
}
func TestDiscoveryManifestValidation(t *testing.T) {
	lab := newLab(t)
	var bad []string
	for _, id := range []string{"A-channel", "under_score", "double--dash", "a", strings.Repeat("a", 49), "-leading", "trailing-", "7channel"} {
		bad = append(bad, install(t, lab.root, id, "normal", "1.0.0"))
	}
	for _, id := range []string{"schema-channel", "protocol-channel", "mismatch-channel", "broken-json"} {
		path := install(t, lab.root, id, "normal", "1.0.0")
		switch id {
		case "schema-channel":
			rewrite(t, path, func(value obj) { value["schema_version"] = 99 })
		case "protocol-channel":
			rewrite(t, path, func(value obj) { value["protocol"] = "unknown.adapter.v9" })
		case "mismatch-channel":
			rewrite(t, path, func(value obj) { value["id"] = "declared-channel" })
		case "broken-json":
			put(t, filepath.Join(path, manifestFile), []byte("{"), 0600)
		}
		bad = append(bad, path)
	}
	healthy := install(t, lab.root, "ok", "normal", "1.0.0")
	long := install(t, lab.root, strings.Repeat("b", 48), "normal", "1.0.0")
	server := lab.start(t)
	inv := catalog(t, server, true)
	for _, path := range bad {
		t.Run(filepath.Base(path), func(t *testing.T) {
			if filepath.Base(path) == "mismatch-channel" && hasDiagnostic(inv.Diagnostics, "declared-channel") {
				if len(entries(t, inv, "declared-channel")) != 0 || len(entries(t, inv, "mismatch-channel")) != 0 {
					t.Fatal("mismatched ID loaded")
				}
				notProbed(t, path)
				return
			}
			rejected(t, inv, path, filepath.Base(path))
			if filepath.Base(path) == "mismatch-channel" && len(entries(t, inv, "declared-channel")) != 0 {
				t.Fatal("mismatched ID loaded")
			}
		})
	}
	checkCatalog(t, inv, healthy, "ok")
	checkCatalog(t, inv, long, filepath.Base(long))
}
func TestDiscoveryIdentityAndRoots(t *testing.T) {
	lab := newLab(t)
	second := dir(t, filepath.Join(lab.base, "secondary"))
	first := install(t, lab.root, "priority-channel", "normal", "1.0.0")
	duplicate := install(t, second, "priority-channel", "normal", "2.0.0")
	reserved := []string{"codex", "claude", "antigravity", "deepseek-harness"}
	for _, id := range reserved {
		install(t, lab.root, id, "normal", "2.0.0")
	}
	outside := install(t, lab.tools, "path-only-channel", "normal", "1.0.0")
	relative := "not-an-absolute-root"
	server := lab.start(t, lab.root, second, relative)
	inv := catalog(t, server, false)
	checkCatalog(t, inv, first, "priority-channel")
	if !hasDiagnostic(inv.Diagnostics, duplicate) || !hasDiagnostic(inv.Diagnostics, relative) {
		t.Fatalf("missing duplicate or relative root diagnostic: %v", inv.Diagnostics)
	}
	notProbed(t, duplicate)
	notProbed(t, outside)
	if len(entries(t, inv, "path-only-channel")) != 0 || len(entries(t, inv, "reference-adapter")) != 0 {
		t.Fatal("discovered non-installed adapter")
	}
	for _, id := range reserved {
		t.Run(id, func(t *testing.T) {
			path := filepath.Join(lab.root, id)
			// A real macOS installation can be discovered outside the lab PATH.
			// Its identity must remain built-in; the reserved fixture is never probed.
			for _, row := range entries(t, inv, id) {
				if field[string](t, row, "source") != "builtin" || field[string](t, row, "plugin_path") != "" {
					t.Fatalf("external adapter claimed reserved identity %q: %s", id, row["plugin_path"])
				}
			}
			if !hasDiagnostic(inv.Diagnostics, path) {
				t.Fatalf("no rejection diagnostic naming reserved adapter %s", id)
			}
			notProbed(t, path)
		})
	}
}
func TestEntrypointContainment(t *testing.T) {
	lab := newLab(t)
	ordinary := install(t, lab.root, "inside-channel", "normal", "1.0.0")
	outside := filepath.Join(lab.root, "owned-inert-file")
	put(t, outside, []byte("inert test-owned file\n"), 0700)
	names := []string{"absolute-channel", "traversal-channel", "symlink-channel", "missing-entry", "dir-entry", "non-executable"}
	for _, id := range names {
		path := install(t, lab.root, id, "normal", "1.0.0")
		target := "entry.cjs"
		switch id {
		case "absolute-channel":
			target = outside
		case "traversal-channel":
			target = "../owned-inert-file"
		case "symlink-channel":
			target = "outside-link"
			check(t, os.Symlink(outside, filepath.Join(path, target)))
		case "missing-entry":
			target = "missing"
		case "dir-entry":
			target = "directory"
			dir(t, filepath.Join(path, target))
		case "non-executable":
			check(t, os.Chmod(filepath.Join(path, target), 0600))
		}
		rewrite(t, path, func(value obj) { value["entrypoint"] = target })
	}
	inv := catalog(t, lab.start(t), false)
	checkCatalog(t, inv, ordinary, "inside-channel")
	for _, id := range names {
		t.Run(id, func(t *testing.T) { rejected(t, inv, filepath.Join(lab.root, id), id) })
	}
}
