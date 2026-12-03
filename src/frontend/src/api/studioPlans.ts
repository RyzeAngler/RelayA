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
  settings: (roomID: string, settings: OrchestrationSettings) =>
    requestStudio<StudioRoom>(`${roomPath(roomID)}/orchestration`, {
      method: "PATCH",
      body: settings,
    }),
  edit: (plan: ExecutionPlan, nodes: PlanNode[]) =>
    requestStudio<ExecutionPlan>(planPath(plan), {
      method: "PATCH",
      body: { nodes, revision: plan.revision },
    }),
  action: (
    plan: ExecutionPlan,
    action: "confirm" | "cancel" | "resume",
    decision?: { node_id: string; action: "retry" | "skip"; note: string },
  ) =>
    requestStudio<ExecutionPlan>(`${planPath(plan)}/${action}`, {
      method: "POST",
      body: action === "confirm" ? { revision: plan.revision } : decision,
    }),
  artifact: (plan: ExecutionPlan, node: PlanNode, signal?: AbortSignal) =>
    requestStudio<{ content: string }>(
      `${planPath(plan)}/nodes/${encodeURIComponent(node.id)}/artifact`,
      { signal },
    ),
};
