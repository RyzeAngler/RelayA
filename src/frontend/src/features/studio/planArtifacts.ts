import { queryOptions } from "@tanstack/react-query";
import { studioPlans } from "../../api/studioPlans";
import type { ExecutionPlan, PlanNode } from "../../types/studioPlans";

export interface PlanArtifact {
  plan: ExecutionPlan;
  node: PlanNode;
}

export function hasArtifactReceipt(node: PlanNode) {
  return Boolean(node.output_file && node.message_id && node.verdict);
}

export function artifactAvailability(plan: ExecutionPlan, node: PlanNode) {
  if (hasArtifactReceipt(node)) return "delivered";
  if (
    plan.status !== "canceled" &&
    ["pending", "ready", "running"].includes(node.status)
  )
    return "waiting";
  return "unavailable";
}

export function indexPlanArtifacts(
  plan: ExecutionPlan,
  sessionPlans: ExecutionPlan[],
) {
  const byPath = new Map<string, PlanArtifact>();
  for (const earlier of sessionPlans) {
    if (
      earlier.room_id !== plan.room_id ||
      earlier.session_id !== plan.session_id ||
      earlier.plan_seq >= plan.plan_seq
    )
      continue;
    for (const node of earlier.nodes) {
      if (hasArtifactReceipt(node))
        byPath.set(node.output_file.toLowerCase(), { plan: earlier, node });
    }
  }
  // A dependency on a producer in this plan remains pending until that producer delivers.
  for (const node of plan.nodes) {
    if (node.output_file)
      byPath.set(node.output_file.toLowerCase(), { plan, node });
  }
  return byPath;
}

export function planArtifactQuery({ plan, node }: PlanArtifact) {
  return queryOptions({
    queryKey: [
      "studio",
      "artifact",
      plan.room_id,
      plan.session_id,
      plan.id,
      node.id,
      node.output_file,
      node.message_id,
    ],
    queryFn: ({ signal }) => studioPlans.artifact(plan, node, signal),
    staleTime: Infinity,
    retry: false,
  });
}

export function splitArtifactDocument(content: string) {
  const header = /^---\r?\n[\s\S]*?\r?\n---(?:\r?\n|$)/.exec(content);
  return {
    metadata: header?.[0].trimEnd() ?? "",
    body: content.slice(header?.[0].length ?? 0).trim(),
  };
}
