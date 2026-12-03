package gitinspect

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestNonGitDirectoryIsNotAnAccessFailure(t *testing.T) {
	root := t.TempDir()
	inspector := New()
	if _, err := inspector.Snapshot(t.Context(), root); !errors.Is(err, ErrNotGitRepository) {
		t.Fatalf("ordinary directory: %v", err)
	}
	if _, err := inspector.Snapshot(t.Context(), filepath.Join(root, "gone")); !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrNotGitRepository) {
		t.Fatalf("missing directory: %v", err)
	}
	diff, err := inspector.ReadDiff(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(diff)
	if err != nil || string(raw) != `{"is_git_repo":false,"branch":"","diff":""}` {
		t.Fatalf("diff contract: %s, %v", raw, err)
	}
	if path, err := inspector.CanonicalPath(root, "new/document.md"); err != nil || path != "new/document.md" {
		t.Fatalf("overlap path: %q, %v", path, err)
	}
}
