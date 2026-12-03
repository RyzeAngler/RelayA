package agentruntime_test

import (
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func TestAgentMetadataIsCompleteAndImmutable(t *testing.T) {
	kinds := agentruntime.AgentTypes()
	if len(kinds) != 4 {
		t.Fatalf("unexpected driver count %d", len(kinds))
	}
	seen := make(map[string]bool)
	for _, kind := range kinds {
		info, ok := agentruntime.AgentInfo(kind)
		if !ok || info.Type != kind || info.DisplayName == "" || info.DefaultExecutable == "" || info.ExecutableEnv == "" || seen[info.DefaultExecutable] {
			t.Fatalf("invalid metadata %+v", info)
		}
		seen[info.DefaultExecutable] = true
	}
	kinds[0] = "mutated"
	if agentruntime.AgentTypes()[0] != agentruntime.Codex {
		t.Fatal("metadata list is mutable through a caller")
	}
	if _, ok := agentruntime.AgentInfo("missing"); ok {
		t.Fatal("unknown driver accepted")
	}
}
