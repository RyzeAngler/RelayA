package sessionfiles

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"testing"
)

func memoryTestDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func TestMemoryReplacementRefusesUnverifiedFiles(t *testing.T) {
	for _, tc := range []struct{ name, current, stage string }{
		{"unknown official file", "modified after intent", "new"},
		{"unknown stage", "old", "unverified"},
		{"unrelated stage after publication", "new", "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			if err = root.WriteFile("memory.jsonl", []byte(tc.current), 0600); err != nil {
				t.Fatal(err)
			}
			if err = StageMemory(root, func(w io.Writer) error { _, err := io.WriteString(w, tc.stage); return err }); err != nil {
				t.Fatal(err)
			}
			if err = PublishMemory(root, memoryTestDigest("old"), memoryTestDigest("new")); err == nil {
				t.Fatal("accepted unverified replacement")
			}
			for name, want := range map[string]string{"memory.jsonl": tc.current, rewriteStage: tc.stage} {
				raw, err := root.ReadFile(name)
				if err != nil || string(raw) != want {
					t.Fatalf("%s changed on failure: %q %v", name, raw, err)
				}
			}
		})
	}
}
