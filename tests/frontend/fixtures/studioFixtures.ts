import type { AgentUsageSummary } from "../../../src/frontend/src/types/monitor";
import {
  formatAgentFallback,
  type RoomAgent,
  type RoomMessage,
  type StudioAgentType,
} from "../../../src/frontend/src/types/studio";
export function roomAgent(type: StudioAgentType = "codex"): RoomAgent {
  return {
    id: `agent-${type}`,
    room_id: "room-1",
    agent_type: type,
    display_name: formatAgentFallback(type),
    model_name: "",
    provider_session_id: `native-${type}`,
    native_storage_hint: "用户原生会话目录",
    active_checkpoint_id: null,
    last_synced_seq: 7,
    turn_status: "idle",
    active_pid: 0,
    context_limit_tokens: 0,
    last_context_tokens: 0,
    context_occupancy_status: "unknown",
    last_error: "",
    updated_at: "2026-11-27T12:00:00Z",
  };
}
export function usageSummary(
  agent_type: StudioAgentType = "codex",
): AgentUsageSummary {
  return {
    agent_type,
    uncached_input_tokens: 80,
    cached_input_tokens: 20,
    cache_write_tokens: 0,
    output_tokens: 10,
    reasoning_tokens: 0,
    total_input_tokens: 100,
    total_tokens: 110,
    cache_hit_rate: 0.2,
    estimated_cost_usd: null,
    requests: 1,
    ttft_ms: null,
    latency_ms: null,
    tps: null,
    context: {
      status: "unknown",
      tokens: null,
      limit_tokens: null,
      percent: null,
    },
    breakdown: [
      "system_prompt",
      "builtin_tools",
      "mcp_tools",
      "skills",
      "user_rules",
      "user_messages",
      "assistant_messages",
      "tool_results",
      "subagent_messages",
      "checkpoints",
    ].map((category) => ({ category, tokens: null })),
    quota_pools: [],
    data_source: "cli_stream",
    usage_granularity: "turn_aggregate",
    diagnostic: "",
  };
}
export function roomMessage(): RoomMessage {
  return {
    id: "message-1",
    room_id: "room-1",
    seq: 2,
    sender_kind: "agent",
    sender_agent_id: "agent-codex",
    no_file_edit_requested: false,
    content_markdown: "已完成调整。\n```go\nfmt.Println(1)\n```",
    trace_steps: [
      {
        type: "tool_step",
        name: "edit_file",
        capability_kind: "tool",
        raw_json: { file: "src/change.go", result: "edited" },
      },
      { type: "raw_usage", raw_json: { input_tokens: 100 } },
    ],
    touched_files: ["src/change.go"],
    conflict_alert: {
      files: ["src/change.go"],
      room_agent_ids: ["agent-codex", "agent-antigravity"],
      message: "同一文件有并行改动",
      detected_at: "2026-11-27T12:00:00Z",
    },
    git_diff_stat: "src/change.go | 2 +-",
    status: "completed",
    created_at: "2026-11-27T12:00:00Z",
  };
}
