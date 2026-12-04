import type { StudioRoom } from "../types/studio";
import type {
  PlanDraftInput,
  ExecutionPlan,
  PlanNode,
} from "../types/studioPlans";
import { requestStudio } from "./studioApi";

const roomPath = (roomID: string) => `/rooms/${encodeURIComponent(roomID)}`;
const planPath = (plan: ExecutionPlan) =>
  `${roomPath(plan.room_id)}/plans/${encodeURIComponent(plan.id)}`;

export type OrchestrationSettings = Pick<
  StudioRoom,
  "host_agent_id" | "always_use_host" | "max_handoff_hops"
>;

export const studioPlans = {
  list: (roomID: string, signal?: AbortSignal) =>
    requestStudio<{ plans: ExecutionPlan[] | null }>(
      `${roomPath(roomID)}/plans`,
      { signal },
    ),
  draft: (input: PlanDraftInput) =>
    requestStudio<ExecutionPlan>(`${roomPath(input.room_id)}/plans/draft`, {
      method: "POST",
      body: input,
    }),
  settings: (roomID: string, settings: Partial<OrchestrationSettings>) =>
    requestStudio<StudioRoom>(`${roomPath(roomID)}/orchestration`, {
      method: "PATCH",
      body: settings,
    }),
  action: (plan: ExecutionPlan, action: "confirm" | "cancel") =>
    requestStudio<ExecutionPlan>(`${planPath(plan)}/${action}`, {
      method: "POST",
      body: action === "confirm" ? { revision: plan.revision } : undefined,
    }),
  resolve: (
    plan: ExecutionPlan,
    node: PlanNode,
    action: "retry" | "recheck",
    paths?: string[],
  ) =>
    requestStudio<ExecutionPlan>(planPath(plan) + "/resume", {
      method: "POST",
      body: { node_id: node.id, action, paths },
    }),
  artifact: (
    plan: ExecutionPlan,
    node: PlanNode,
    signal?: AbortSignal,
    path?: string,
  ) =>
    requestStudio<{ content: string }>(
      `${planPath(plan)}/nodes/${encodeURIComponent(node.id)}/artifact${path ? `?path=${encodeURIComponent(path)}` : ""}`,
      { signal },
    ),
};
