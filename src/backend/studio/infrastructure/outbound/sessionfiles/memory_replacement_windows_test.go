package sessionfiles

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsMemoryReplacementRetriesAfterSharingViolation(t *testing.T) {
	path := t.TempDir()
	root, err := os.OpenRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = root.WriteFile("memory.jsonl", []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = StageMemory(root, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(filepath.Join(path, "memory.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	publishErr := PublishMemory(root, memoryTestDigest("old"), memoryTestDigest("new"))
	if err = windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	if publishErr == nil {
		t.Fatal("replaced file held without delete sharing")
	}
	for name, want := range map[string]string{"memory.jsonl": "old", rewriteStage: "new"} {
		body, err := root.ReadFile(name)
		if err != nil || string(body) != want {
			t.Fatalf("after failed publish: %s = %q, %v", name, body, err)
		}
	}
	if err = PublishMemory(root, memoryTestDigest("old"), memoryTestDigest("new")); err != nil {
		t.Fatal(err)
	}
	body, err := root.ReadFile("memory.jsonl")
	if err != nil || string(body) != "new" {
		t.Fatalf("retry: %q, %v", body, err)
	}
}
