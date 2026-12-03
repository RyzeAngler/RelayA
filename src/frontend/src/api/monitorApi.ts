import { queryOptions } from "@tanstack/react-query";
import type {
  AgentUsageSummary,
  CapabilityKind,
  CapabilityUsageItem,
  UsageOverview,
} from "../types/monitor";
import type { StudioAgentType } from "../types/studio";
import { requestStudio } from "./studioApi";
export const monitorApi = {
  overview: (signal?: AbortSignal) =>
    requestStudio<UsageOverview>("/usage/overview", { signal }),
  summary: (agent: StudioAgentType, signal?: AbortSignal) =>
    requestStudio<AgentUsageSummary>(`/usage/agents/${agent}/summary`, {
      signal,
    }),
  capabilities: (
    agent: StudioAgentType,
    kind: CapabilityKind | "all",
    signal?: AbortSignal,
  ) =>
    requestStudio<{
      agent_type: StudioAgentType;
      items: CapabilityUsageItem[];
    }>(
      `/usage/agents/${agent}/capabilities${kind === "all" ? "" : `?kind=${kind}`}`,
      { signal },
    ),
  refresh: () =>
    requestStudio<UsageOverview>("/usage/refresh", { method: "POST" }),
};
export const monitorQueries = {
  overview: () =>
    queryOptions({
      queryKey: ["studio", "usage", "overview"],
      queryFn: ({ signal }) => monitorApi.overview(signal),
      refetchInterval: 30000,
    }),
  summary: (agent: StudioAgentType) =>
    queryOptions({
      queryKey: ["studio", "usage", "summary", agent],
      queryFn: ({ signal }) => monitorApi.summary(agent, signal),
      refetchInterval: 30000,
    }),
  capabilities: (agent: StudioAgentType, kind: CapabilityKind | "all") =>
    queryOptions({
      queryKey: ["studio", "usage", "capabilities", agent, kind],
      queryFn: ({ signal }) => monitorApi.capabilities(agent, kind, signal),
      refetchInterval: 30000,
    }),
};
