import type { StudioAgentType } from "./studio";
export interface ContextOccupancy {
  status: "exact" | "unknown";
  tokens: number | null;
  limit_tokens: number | null;
  percent: number | null;
}
export interface QuotaPool {
  id?: string;
  provider: string;
  pool_name: string;
  remaining_percent: number | null;
  reset_at: string | null;
  stale: boolean;
  source_note: string;
  observed_at: string;
}
export interface AgentUsageSummary {
  installed?: boolean;
  agent_type: StudioAgentType;
  display_name?: string;
  uncached_input_tokens: number;
  cached_input_tokens: number;
  cache_write_tokens: number;
  output_tokens: number;
  reasoning_tokens: number;
  total_input_tokens: number;
  total_tokens: number;
  cache_hit_rate: number | null;
  estimated_cost_usd: number | null;
  requests: number;
  ttft_ms: number | null;
  latency_ms: number | null;
  tps: number | null;
  context: ContextOccupancy;
  breakdown: { category: string; tokens: number | null }[];
  quota_pools: QuotaPool[];
  data_source: string;
  usage_granularity: string;
  diagnostic: string;
}
export interface UsageOverview {
  agents: AgentUsageSummary[];
  total_tokens: number;
  observed_at: string;
}
export type CapabilityKind = "tool" | "mcp" | "skill" | "rule";
export interface CapabilityUsageItem {
  id: string;
  agent_type: StudioAgentType;
  room_agent_id: string;
  capability_kind: CapabilityKind;
  server_or_namespace: string;
  name: string;
  call_count: number;
  duration_ms: number;
  estimated_tokens: number;
  estimated_tokens_known: boolean;
}
