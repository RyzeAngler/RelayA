package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/suxuan/suxuan/src/backend/pkg/filelock"
)

// A second daemon must stop before opening or recovering the active database.
// Deliberately supply bytes SQLite cannot open, so any attempt to recover it
// instead of respecting the owner is observable in the returned error.
func TestSecondStudioStopsBeforeDatabaseRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "studio.db")
	prior := []byte("owned by the active Studio")
	if err := os.WriteFile(path, prior, 0600); err != nil {
		t.Fatal(err)
	}
	release, err := acquireControlDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	err = run(t.Context(), config{dbPath: path, ipcPath: filepath.Join(dir, "second.sock"), httpAddress: "127.0.0.1:19199", apiToken: "test"}, slog.Default())
	if !errors.Is(err, filelock.ErrBusy) {
		t.Fatalf("second Studio proceeded beyond the owner check: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(prior) {
		t.Fatalf("active database was touched: %v", err)
	}
}
