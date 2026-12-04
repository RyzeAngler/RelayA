package usage_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/usage"
)

func TestCapabilityTelemetryKeepsCommandBodiesOutOfSQLiteAndWAL(t *testing.T) {
	f := newUsageFixture(t, nil)
	const marker = "stage-delivery-body-2dca670a"
	command := "cat > delivery.md <<'EOF'\n# Document\n" + marker + "\nEOF"
	for seq, tc := range []struct {
		agent                agentruntime.AgentType
		name, item, expected string
	}{
		{agentruntime.Codex, command, "commandExecution", "commandExecution"},
		{agentruntime.Codex, "env", "command_execution", "commandExecution"},
		{agentruntime.Antigravity, "run_command", "", "run_command"},
		{agentruntime.DeepSeekHarness, "Bash", "", "Bash"},
		{agentruntime.Claude, "Write", "", "Write"},
		{"external", command, "", "tool"},
	} {
		o := observation(tc.agent, "agent", "session", fmt.Sprint(seq), "", 0, 0, 0)
		raw, err := json.Marshal(map[string]any{"item": map[string]any{"type": tc.item, "command": command}})
		mustUsage(t, err)
		o.Event = agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "tool", Name: tc.name, RawJSON: raw}
		mustUsage(t, f.service.Observe(t.Context(), o))
		var stored string
		mustUsage(t, f.db.QueryRow("SELECT name FROM usage_capability_events ORDER BY rowid DESC LIMIT 1").Scan(&stored))
		if o.Event.Name != tc.name || stored != tc.expected {
			t.Errorf("%s live label changed or telemetry name persisted argument data; expected %q, got %q", tc.agent, tc.expected, stored)
		}
	}
	var dbFile string
	mustUsage(t, f.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&dbFile))
	// Checkpoint copies WAL pages into the database and keeps the WAL visible.
	_, err := f.db.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	mustUsage(t, err)
	for _, file := range []string{dbFile, dbFile + "-wal"} {
		data, err := os.ReadFile(file)
		mustUsage(t, err)
		if bytes.Contains(data, []byte(marker)) {
			t.Errorf("found command body in %s", file)
		}
	}
}

func TestCapabilityExtractionAndSQLiteAggregationPreserveFourKindsAndUnknownTokens(t *testing.T) {
	f := newUsageFixture(t, nil)
	base := observation(agentruntime.Codex, "agent", "native", "execution", "turn_aggregate", 0, 0, 0)
	for _, item := range []struct {
		kind, name, id string
		seconds        float64
	}{
		{"tool", "read", "read-1", 0.125}, {"tool", "read", "read-2", 0.375},
		{"mcp", "docs/search", "mcp-1", 1.25}, {"mcp", "docs/search", "mcp-2", 0.75},
		{"skill", "passage-illustrator", "skill-1", 0.2}, {"rule", "AGENTS.md", "rule-1", 0},
	} {
		event := base
		event.Event = agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: item.kind, Name: item.name,
			RawJSON: json.RawMessage(fmt.Sprintf(`{"type":"item.completed","item":{"id":%q},"step_update":{"duration_seconds":%g}}`, item.id, item.seconds))}
		mustUsage(t, f.service.Observe(t.Context(), event))
		mustUsage(t, f.service.Observe(t.Context(), event))
	}
	items, err := f.service.Capabilities(t.Context(), usage.Filter{AgentType: "codex", RoomAgentID: "agent"})
	mustUsage(t, err)
	if len(items) != 4 {
		t.Fatalf("capability kinds collapsed or duplicate counted: %+v", items)
	}
	for _, item := range items {
		if item.EstimatedTokensKnown || item.EstimatedTokens != 0 || item.AgentType != "codex" || item.RoomAgentID != "agent" {
			t.Fatalf("invented tokens or lost attribution: %+v", item)
		}
		switch item.CapabilityKind {
		case "tool":
			if item.CallCount != 2 || item.DurationMS != 500 {
				t.Fatalf("tool aggregation=%+v", item)
			}
		case "mcp":
			if item.CallCount != 2 || item.DurationMS != 2000 || item.ServerOrNamespace != "docs" || item.Name != "search" {
				t.Fatalf("MCP aggregation=%+v", item)
			}
		case "skill":
			if item.CallCount != 1 || item.DurationMS != 200 {
				t.Fatalf("skill aggregation=%+v", item)
			}
		case "rule":
			if item.CallCount != 1 || item.DurationMS != 0 {
				t.Fatalf("rule aggregation=%+v", item)
			}
		default:
			t.Fatalf("unexpected capability kind %q", item.CapabilityKind)
		}
	}
	filtered, err := f.service.Capabilities(t.Context(), usage.Filter{AgentType: "codex", Kind: "mcp"})
	mustUsage(t, err)
	if len(filtered) != 1 || filtered[0].CapabilityKind != "mcp" {
		t.Fatalf("kind filter=%+v", filtered)
	}
	isolated, err := f.service.Capabilities(t.Context(), usage.Filter{AgentType: "deepseek-harness"})
	mustUsage(t, err)
	if len(isolated) != 0 {
		t.Fatalf("capabilities leaked across agents: %+v", isolated)
	}
}

func TestCapabilityIgnoresIncompleteStepsAndParsesDeepSeekMCPNamespace(t *testing.T) {
	for _, raw := range []string{`{"type":"item.started"}`, `{"type":"item.updated"}`, `{"step_update":{"state":"ACTIVE"}}`} {
		_, ok, err := usage.ExtractCapability(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "tool", Name: "edit", RawJSON: json.RawMessage(raw)})
		mustUsage(t, err)
		if ok {
			t.Fatalf("counted incomplete tool step: %s", raw)
		}
	}
	item, ok, err := usage.ExtractCapability(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "mcp", Name: "mcp__docs__search", RawJSON: json.RawMessage(`{"jsonrpc":"2.0","method":"session.event","params":{"event":{"type":"tool/call","data":{"callId":"one"}}}}`)})
	mustUsage(t, err)
	if !ok || item.ServerOrNamespace != "docs" || item.Name != "search" {
		t.Fatalf("DeepSeek MCP namespace lost: %+v", item)
	}
}

func TestCapabilityWithoutRawPayloadDoesNotMergeDistinctTools(t *testing.T) {
	a, ok, err := usage.ExtractCapability(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "tool", Name: "read"})
	mustUsage(t, err)
	if !ok {
		t.Fatal("tool not extracted")
	}
	b, ok, err := usage.ExtractCapability(agentruntime.NormalizedStreamEvent{Type: agentruntime.ToolStep, CapabilityKind: "tool", Name: "write"})
	mustUsage(t, err)
	if !ok || a.ID == b.ID {
		t.Fatal("distinct tools with optional raw JSON share an idempotency key")
	}
}
