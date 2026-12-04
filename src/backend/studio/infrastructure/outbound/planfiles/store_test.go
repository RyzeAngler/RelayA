package planfiles

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestCaptureRequiresVerifierVerdictAndMatchingProvenance(t *testing.T) {
	store := Store{}
	root := t.TempDir()
	plan := chatroom.ExecutionPlan{SessionID: "s", PlanSeq: 1}
	node := chatroom.PlanNode{ID: "n", Role: "verifier", OutputFile: path.Join("docs", ".suxuan", "s", "n.md")}
	if err := store.EnsureSnapshot(root, plan); err != nil {
		t.Fatal(err)
	}
	for _, reply := range []string{"looks good", "---\nverdict: maybe\n---\nno result", "---\nnode_id: other\nverdict: pass\n---\nwrong node"} {
		if _, err := store.Capture(root, plan, node, reply); err == nil {
			t.Fatalf("accepted %q", reply)
		}
	}
	file := filepath.Join(root, node.OutputFile)
	if err := os.WriteFile(file, []byte("---\nverdict: pass\n---\nintermediate draft"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := store.RequireNewOutput(root, plan.SessionID, node.OutputFile); err == nil {
		t.Fatal("existing output accepted at admission")
	}
	verdict, err := store.Capture(root, plan, node, "---\nverdict: blocked\n---\nmissing raw data")
	if err != nil || verdict != chatroom.VerdictBlocked {
		t.Fatalf("capture %s, %v", verdict, err)
	}
	normalized, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(normalized), "plan_seq: 1") || !strings.Contains(string(normalized), "missing raw data") || strings.Contains(string(normalized), "intermediate draft") {
		t.Fatalf("missing normalized provenance: %s %v", normalized, err)
	}
}
